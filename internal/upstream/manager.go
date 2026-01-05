package upstream

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/deepwind/emailrelay/internal/config"
	"github.com/deepwind/emailrelay/internal/database"
)

// Manager manages multiple upstream providers
type Manager struct {
	mu              sync.RWMutex
	senders         map[string]*Sender
	pools           map[string]*Pool
	circuitBreakers map[string]*CircuitBreaker
	defaultProvider string
	repo            *database.Repository
	cfg             config.UpstreamConfig
	logger          *slog.Logger
	stopRetry       chan struct{} // Signal to stop retry worker
}

// NewManager creates a new upstream manager
func NewManager(cfg config.UpstreamConfig, repo *database.Repository, logger *slog.Logger) (*Manager, error) {
	m := &Manager{
		senders:         make(map[string]*Sender),
		pools:           make(map[string]*Pool),
		circuitBreakers: make(map[string]*CircuitBreaker),
		defaultProvider: cfg.DefaultProvider,
		repo:            repo,
		cfg:             cfg,
		logger:          logger,
		stopRetry:       make(chan struct{}),
	}

	// Initialize providers from config
	for _, providerCfg := range cfg.Providers {
		if providerCfg.Enabled {
			if err := m.AddProvider(providerCfg); err != nil {
				logger.Error("failed to add provider from config",
					"provider", providerCfg.Name,
					"error", err,
				)
			}
		}
	}

	// Load providers from database
	providers, err := repo.ListEnabledProviders()
	if err != nil {
		logger.Warn("failed to load providers from database", "error", err)
	} else {
		for _, p := range providers {
			if _, exists := m.senders[p.Name]; !exists {
				providerCfg := config.ProviderConfig{
					Name:         p.Name,
					Host:         p.Host,
					Port:         p.Port,
					Username:     p.Username,
					Password:     p.Password,
					UseTLS:       p.UseTLS,
					SkipStartTLS: p.SkipStartTLS,
					PoolSize:     p.PoolSize,
					Enabled:      p.Enabled,
				}
				if err := m.AddProvider(providerCfg); err != nil {
					logger.Error("failed to add provider from database",
						"provider", p.Name,
						"error", err,
					)
				}
			}
		}
	}

	logger.Info("upstream manager initialized",
		"providers", len(m.senders),
		"default", m.defaultProvider,
	)

	return m, nil
}

// AddProvider adds a new provider to the manager
func (m *Manager) AddProvider(cfg config.ProviderConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Check if already exists
	if _, exists := m.senders[cfg.Name]; exists {
		return fmt.Errorf("provider %s already exists", cfg.Name)
	}

	// Create connection pool
	pool, err := NewPool(cfg, m.logger)
	if err != nil {
		return fmt.Errorf("failed to create pool: %w", err)
	}

	// Create circuit breaker
	cb := NewCircuitBreaker(
		m.cfg.CircuitBreaker.FailureThreshold,
		m.cfg.CircuitBreaker.RecoveryTimeout,
	)

	// Create sender
	sender := NewSender(
		pool,
		cb,
		m.cfg.MaxRetries,
		m.cfg.RetryBaseDelay,
		m.cfg.RetryMaxDelay,
		m.repo,
		m.logger.With("provider", cfg.Name),
	)

	m.pools[cfg.Name] = pool
	m.circuitBreakers[cfg.Name] = cb
	m.senders[cfg.Name] = sender

	m.logger.Info("added provider", "name", cfg.Name)
	return nil
}

// RemoveProvider removes a provider from the manager
func (m *Manager) RemoveProvider(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	pool, exists := m.pools[name]
	if !exists {
		return fmt.Errorf("provider %s not found", name)
	}

	// Close the pool
	pool.Close()

	delete(m.pools, name)
	delete(m.circuitBreakers, name)
	delete(m.senders, name)

	m.logger.Info("removed provider", "name", name)
	return nil
}

// Send sends an email through the specified or default provider
func (m *Manager) Send(ctx context.Context, email *database.Email) error {
	m.mu.RLock()
	
	// Determine which provider to use
	providerName := email.Provider
	if providerName == "" {
		providerName = m.defaultProvider
	}

	sender, exists := m.senders[providerName]
	if !exists {
		// Try to find any available sender
		for name, s := range m.senders {
			sender = s
			providerName = name
			break
		}
	}
	m.mu.RUnlock()

	if sender == nil {
		return errors.New("no upstream providers available")
	}

	// Update email with provider name
	if err := m.repo.MarkEmailAsSending(email.ID, providerName); err != nil {
		m.logger.Error("failed to update email status", "error", err)
	}

	// Send the email
	err := sender.Send(ctx, email)

	// Update final status
	if err != nil {
		// Increment retry count and get the new count
		newRetryCount, incrErr := m.repo.IncrementRetryCount(email.ID)
		if incrErr != nil {
			m.logger.Error("failed to increment retry count", "error", incrErr)
		}
		
		// Check if we've exceeded max retries
		if newRetryCount >= m.cfg.MaxRetries {
			m.repo.UpdateEmailStatus(email.ID, database.EmailStatusFailed, err.Error())
			m.logger.Warn("email permanently failed after max retries",
				"email_id", email.ID,
				"retry_count", newRetryCount,
				"max_retries", m.cfg.MaxRetries,
			)
		} else {
			m.repo.UpdateEmailStatus(email.ID, database.EmailStatusRetry, err.Error())
			m.logger.Info("email marked for retry",
				"email_id", email.ID,
				"retry_count", newRetryCount,
				"max_retries", m.cfg.MaxRetries,
			)
		}
		return err
	}

	m.repo.UpdateEmailStatus(email.ID, database.EmailStatusSent, "")
	return nil
}

// StartRetryWorker starts a background worker to process retries
func (m *Manager) StartRetryWorker() {
	m.logger.Info("starting retry worker")
	go func() {
		ticker := time.NewTicker(m.cfg.RetryBaseDelay)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				m.processRetries()
			case <-m.stopRetry:
				m.logger.Info("retry worker stopped")
				return
			}
		}
	}()
}

// processRetries fetches and attempts to resend emails in retry status
func (m *Manager) processRetries() {
	// Use a conservative limit for each cycle
	emails, err := m.repo.GetPendingEmails(100)
	if err != nil {
		m.logger.Error("failed to get pending emails for retry", "error", err)
		return
	}

	// Limit concurrent retries to avoid resource exhaustion
	const maxConcurrent = 10
	sem := make(chan struct{}, maxConcurrent)

	for _, email := range emails {
		// Only process if status is Retry
		if email.Status != database.EmailStatusRetry {
			continue
		}

		// Acquire semaphore
		sem <- struct{}{}

		m.logger.Debug("retrying email", "email_id", email.ID, "retry_count", email.RetryCount)
		go func(e database.Email) {
			defer func() { <-sem }() // Release semaphore

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()

			if err := m.Send(ctx, &e); err != nil {
				m.logger.Error("retry send failed", "email_id", e.ID, "error", err)
			}
		}(email)
	}
}

// SendAsync sends an email asynchronously
func (m *Manager) SendAsync(email *database.Email) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()

		if err := m.Send(ctx, email); err != nil {
			m.logger.Error("async send failed",
				"email_id", email.ID,
				"error", err,
			)
		}
	}()
}

// GetProviders returns a list of all provider names
func (m *Manager) GetProviders() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	names := make([]string, 0, len(m.senders))
	for name := range m.senders {
		names = append(names, name)
	}
	return names
}

// GetProviderStats returns statistics for a provider
func (m *Manager) GetProviderStats(name string) (*ProviderStats, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	sender, exists := m.senders[name]
	if !exists {
		return nil, fmt.Errorf("provider %s not found", name)
	}

	return &ProviderStats{
		Name:           name,
		CircuitBreaker: sender.CircuitBreakerStats(),
	}, nil
}

// Close closes all pools and stops workers
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Stop retry worker
	close(m.stopRetry)

	for _, pool := range m.pools {
		pool.Close()
	}

	m.logger.Info("upstream manager closed")
}

// ReloadProvider reloads a provider configuration
func (m *Manager) ReloadProvider(cfg config.ProviderConfig) error {
	// Remove existing if present
	m.RemoveProvider(cfg.Name)

	// Add with new config
	if cfg.Enabled {
		return m.AddProvider(cfg)
	}
	return nil
}

// ProviderStats holds provider statistics
type ProviderStats struct {
	Name           string              `json:"name"`
	CircuitBreaker CircuitBreakerStats `json:"circuit_breaker"`
}
