package upstream

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand"
	"time"

	"github.com/deepwind/emailrelay/internal/database"
)

// Sender handles sending emails through upstream providers with retry logic
type Sender struct {
	pool            *Pool
	circuitBreaker  *CircuitBreaker
	maxRetries      int
	retryBaseDelay  time.Duration
	retryMaxDelay   time.Duration
	repo            *database.Repository
	logger          *slog.Logger
}

// NewSender creates a new sender for a provider
func NewSender(
	pool *Pool,
	circuitBreaker *CircuitBreaker,
	maxRetries int,
	retryBaseDelay time.Duration,
	retryMaxDelay time.Duration,
	repo *database.Repository,
	logger *slog.Logger,
) *Sender {
	return &Sender{
		pool:           pool,
		circuitBreaker: circuitBreaker,
		maxRetries:     maxRetries,
		retryBaseDelay: retryBaseDelay,
		retryMaxDelay:  retryMaxDelay,
		repo:           repo,
		logger:         logger,
	}
}

// Send sends an email (single attempt, no internal retry)
func (s *Sender) Send(ctx context.Context, email *database.Email) error {
	recipients, err := database.ParseRecipients(email.To)
	if err != nil {
		return fmt.Errorf("failed to parse recipients: %w", err)
	}

	// Check context
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	// Check circuit breaker
	if !s.circuitBreaker.Allow() {
		s.logger.Warn("circuit breaker open, rejecting send",
			"email_id", email.ID,
			"provider", s.pool.Name(),
		)
		return errors.New("circuit breaker is open")
	}

	// Log attempt
	start := time.Now()
	s.logger.Debug("sending email",
		"email_id", email.ID,
		"provider", s.pool.Name(),
	)

	// Attempt to send
	err = s.pool.Send(email.From, recipients, email.RawData)
	duration := time.Since(start)

	// Log delivery attempt
	s.logDelivery(email.ID, err, duration)

	if err == nil {
		s.circuitBreaker.RecordSuccess()
		s.logger.Info("email sent successfully",
			"email_id", email.ID,
			"provider", s.pool.Name(),
			"duration", duration,
		)
		return nil
	}

	// Record failure
	s.circuitBreaker.RecordFailure()
	s.logger.Warn("send attempt failed",
		"email_id", email.ID,
		"error", err,
	)

	return err
}

// wait implements exponential backoff with jitter
func (s *Sender) wait(ctx context.Context, attempt int) {
	// Calculate delay: min(maxDelay, baseDelay * 2^attempt)
	delay := float64(s.retryBaseDelay) * math.Pow(2, float64(attempt))
	if delay > float64(s.retryMaxDelay) {
		delay = float64(s.retryMaxDelay)
	}

	// Add jitter (0-25% of delay)
	jitter := delay * (0.25 * rand.Float64())
	totalDelay := time.Duration(delay + jitter)

	s.logger.Debug("waiting before retry", "delay", totalDelay)

	select {
	case <-ctx.Done():
	case <-time.After(totalDelay):
	}
}

// logDelivery logs a delivery attempt to the database
func (s *Sender) logDelivery(emailID uint, err error, duration time.Duration) {
	status := "success"
	errMsg := ""
	if err != nil {
		status = "failed"
		errMsg = err.Error()
	}

	log := &database.DeliveryLog{
		EmailID:   emailID,
		Provider:  s.pool.Name(),
		Status:    status,
		Error:     errMsg,
		Duration:  duration.Milliseconds(),
		CreatedAt: time.Now(),
	}

	if err := s.repo.CreateDeliveryLog(log); err != nil {
		s.logger.Error("failed to create delivery log", "error", err)
	}
}

// isPermanentError checks if an error is permanent and should not be retried
func isPermanentError(err error) bool {
	if err == nil {
		return false
	}

	errStr := err.Error()
	
	// SMTP 5xx errors (except 552, 554 which might be temporary)
	permanentCodes := []string{
		"550", "551", "553",  // Mailbox errors
		"500", "501", "502", "503", "504",  // Syntax/command errors
	}

	for _, code := range permanentCodes {
		if len(errStr) >= 3 && errStr[:3] == code {
			return true
		}
	}

	return false
}

// ProviderName returns the provider name
func (s *Sender) ProviderName() string {
	return s.pool.Name()
}

// CircuitBreakerStats returns circuit breaker statistics
func (s *Sender) CircuitBreakerStats() CircuitBreakerStats {
	return s.circuitBreaker.Stats()
}
