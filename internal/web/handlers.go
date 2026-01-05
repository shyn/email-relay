package web

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/deepwind/emailrelay/internal/config"
	"github.com/deepwind/emailrelay/internal/database"
	"github.com/go-chi/chi/v5"
)

// Response helpers

func (s *Server) jsonResponse(w http.ResponseWriter, data interface{}, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		s.logger.Error("failed to encode response", "error", err)
	}
}

func (s *Server) errorResponse(w http.ResponseWriter, message string, status int) {
	s.jsonResponse(w, map[string]string{"error": message}, status)
}

// Stats handlers

func (s *Server) handleGetStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.repo.GetStats()
	if err != nil {
		s.errorResponse(w, "Failed to get stats", http.StatusInternalServerError)
		return
	}

	// Add provider stats
	providerStats := make(map[string]interface{})
	for _, name := range s.manager.GetProviders() {
		if ps, err := s.manager.GetProviderStats(name); err == nil {
			providerStats[name] = ps.CircuitBreaker
		}
	}

	response := map[string]interface{}{
		"emails":    stats,
		"providers": providerStats,
	}

	s.jsonResponse(w, response, http.StatusOK)
}

// Email handlers

func (s *Server) handleListEmails(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	if limit <= 0 || limit > 100 {
		limit = 20
	}

	emails, total, err := s.repo.ListEmails(status, limit, offset)
	if err != nil {
		s.errorResponse(w, "Failed to list emails", http.StatusInternalServerError)
		return
	}

	s.jsonResponse(w, map[string]interface{}{
		"emails": emails,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	}, http.StatusOK)
}

func (s *Server) handleGetEmail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 32)
	if err != nil {
		s.errorResponse(w, "Invalid email ID", http.StatusBadRequest)
		return
	}

	email, err := s.repo.GetEmailByID(uint(id))
	if err != nil {
		s.errorResponse(w, "Email not found", http.StatusNotFound)
		return
	}

	// Get delivery logs
	logs, _, _ := s.repo.ListDeliveryLogs(uint(id), 50, 0)

	s.jsonResponse(w, map[string]interface{}{
		"email": email,
		"logs":  logs,
	}, http.StatusOK)
}

func (s *Server) handleRetryEmail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 32)
	if err != nil {
		s.errorResponse(w, "Invalid email ID", http.StatusBadRequest)
		return
	}

	email, err := s.repo.GetEmailByID(uint(id))
	if err != nil {
		s.errorResponse(w, "Email not found", http.StatusNotFound)
		return
	}

	// Reset status and retry count
	if err := s.repo.UpdateEmailStatus(email.ID, database.EmailStatusPending, ""); err != nil {
		s.errorResponse(w, "Failed to update email status", http.StatusInternalServerError)
		return
	}

	// Trigger async send
	s.manager.SendAsync(email)

	s.jsonResponse(w, map[string]string{"message": "Email queued for retry"}, http.StatusOK)
}

// Provider handlers

type ProviderRequest struct {
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Username     string `json:"username"`
	Password     string `json:"password"`
	UseTLS       bool   `json:"use_tls"`
	SkipStartTLS bool   `json:"skip_starttls"`
	PoolSize     int    `json:"pool_size"`
	Enabled      bool   `json:"enabled"`
	Priority     int    `json:"priority"`
}

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	providers, err := s.repo.ListProviders()
	if err != nil {
		s.errorResponse(w, "Failed to list providers", http.StatusInternalServerError)
		return
	}

	// Add runtime status
	type ProviderWithStatus struct {
		database.Provider
		Active         bool   `json:"active"`
		CircuitState   string `json:"circuit_state,omitempty"`
	}

	result := make([]ProviderWithStatus, len(providers))
	activeProviders := s.manager.GetProviders()
	activeMap := make(map[string]bool)
	for _, name := range activeProviders {
		activeMap[name] = true
	}

	for i, p := range providers {
		result[i] = ProviderWithStatus{
			Provider: p,
			Active:   activeMap[p.Name],
		}
		if ps, err := s.manager.GetProviderStats(p.Name); err == nil {
			result[i].CircuitState = ps.CircuitBreaker.State
		}
	}

	s.jsonResponse(w, result, http.StatusOK)
}

func (s *Server) handleCreateProvider(w http.ResponseWriter, r *http.Request) {
	var req ProviderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.Name == "" || req.Host == "" || req.Port == 0 {
		s.errorResponse(w, "Name, host, and port are required", http.StatusBadRequest)
		return
	}

	if req.PoolSize <= 0 {
		req.PoolSize = 3
	}

	provider := &database.Provider{
		Name:         req.Name,
		Host:         req.Host,
		Port:         req.Port,
		Username:     req.Username,
		Password:     req.Password,
		UseTLS:       req.UseTLS,
		SkipStartTLS: req.SkipStartTLS,
		PoolSize:     req.PoolSize,
		Enabled:      req.Enabled,
		Priority:     req.Priority,
	}

	if err := s.repo.CreateProvider(provider); err != nil {
		s.errorResponse(w, "Failed to create provider", http.StatusInternalServerError)
		return
	}

	// Initialize pool if enabled
	if provider.Enabled {
		cfg := config.ProviderConfig{
			Name:         provider.Name,
			Host:         provider.Host,
			Port:         provider.Port,
			Username:     provider.Username,
			Password:     provider.Password,
			UseTLS:       provider.UseTLS,
			SkipStartTLS: provider.SkipStartTLS,
			PoolSize:     provider.PoolSize,
			Enabled:      provider.Enabled,
		}
		if err := s.manager.AddProvider(cfg); err != nil {
			s.logger.Error("failed to add provider to manager", "error", err)
		}
	}

	s.jsonResponse(w, provider, http.StatusCreated)
}

func (s *Server) handleGetProvider(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 32)
	if err != nil {
		s.errorResponse(w, "Invalid provider ID", http.StatusBadRequest)
		return
	}

	provider, err := s.repo.GetProviderByID(uint(id))
	if err != nil {
		s.errorResponse(w, "Provider not found", http.StatusNotFound)
		return
	}

	s.jsonResponse(w, provider, http.StatusOK)
}

func (s *Server) handleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 32)
	if err != nil {
		s.errorResponse(w, "Invalid provider ID", http.StatusBadRequest)
		return
	}

	provider, err := s.repo.GetProviderByID(uint(id))
	if err != nil {
		s.errorResponse(w, "Provider not found", http.StatusNotFound)
		return
	}

	var req ProviderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// Update fields
	if req.Host != "" {
		provider.Host = req.Host
	}
	if req.Port != 0 {
		provider.Port = req.Port
	}
	if req.Username != "" {
		provider.Username = req.Username
	}
	if req.Password != "" {
		provider.Password = req.Password
	}
	provider.UseTLS = req.UseTLS
	provider.SkipStartTLS = req.SkipStartTLS
	if req.PoolSize > 0 {
		provider.PoolSize = req.PoolSize
	}
	provider.Enabled = req.Enabled
	provider.Priority = req.Priority

	if err := s.repo.UpdateProvider(provider); err != nil {
		s.errorResponse(w, "Failed to update provider", http.StatusInternalServerError)
		return
	}

	// Reload in manager
	cfg := config.ProviderConfig{
		Name:         provider.Name,
		Host:         provider.Host,
		Port:         provider.Port,
		Username:     provider.Username,
		Password:     provider.Password,
		UseTLS:       provider.UseTLS,
		SkipStartTLS: provider.SkipStartTLS,
		PoolSize:     provider.PoolSize,
		Enabled:      provider.Enabled,
	}
	s.manager.ReloadProvider(cfg)

	s.jsonResponse(w, provider, http.StatusOK)
}

func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 32)
	if err != nil {
		s.errorResponse(w, "Invalid provider ID", http.StatusBadRequest)
		return
	}

	provider, err := s.repo.GetProviderByID(uint(id))
	if err != nil {
		s.errorResponse(w, "Provider not found", http.StatusNotFound)
		return
	}

	// Remove from manager first
	s.manager.RemoveProvider(provider.Name)

	if err := s.repo.DeleteProvider(uint(id)); err != nil {
		s.errorResponse(w, "Failed to delete provider", http.StatusInternalServerError)
		return
	}

	s.jsonResponse(w, map[string]string{"message": "Provider deleted"}, http.StatusOK)
}

// Log handlers

func (s *Server) handleListLogs(w http.ResponseWriter, r *http.Request) {
	emailID, _ := strconv.ParseUint(r.URL.Query().Get("email_id"), 10, 32)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	if limit <= 0 || limit > 100 {
		limit = 50
	}

	logs, total, err := s.repo.ListDeliveryLogs(uint(emailID), limit, offset)
	if err != nil {
		s.errorResponse(w, "Failed to list logs", http.StatusInternalServerError)
		return
	}

	s.jsonResponse(w, map[string]interface{}{
		"logs":   logs,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	}, http.StatusOK)
}
