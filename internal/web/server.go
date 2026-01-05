package web

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/deepwind/emailrelay/internal/config"
	"github.com/deepwind/emailrelay/internal/database"
	"github.com/deepwind/emailrelay/internal/upstream"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

//go:embed static/*
var staticFiles embed.FS

// Server represents the HTTP server
type Server struct {
	server   *http.Server
	router   *chi.Mux
	repo     *database.Repository
	manager  *upstream.Manager
	cfg      *config.Config
	logger   *slog.Logger
}

// NewServer creates a new HTTP server
func NewServer(cfg *config.Config, repo *database.Repository, manager *upstream.Manager, logger *slog.Logger) *Server {
	r := chi.NewRouter()

	s := &Server{
		router:  r,
		repo:    repo,
		manager: manager,
		cfg:     cfg,
		logger:  logger,
	}

	// Middleware
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(60 * time.Second))

	// API routes
	r.Route("/api/v1", func(r chi.Router) {
		r.Use(s.basicAuthMiddleware)

		// Statistics
		r.Get("/stats", s.handleGetStats)

		// Emails
		r.Get("/emails", s.handleListEmails)
		r.Get("/emails/{id}", s.handleGetEmail)
		r.Post("/emails/{id}/retry", s.handleRetryEmail)

		// Providers
		r.Get("/providers", s.handleListProviders)
		r.Post("/providers", s.handleCreateProvider)
		r.Get("/providers/{id}", s.handleGetProvider)
		r.Put("/providers/{id}", s.handleUpdateProvider)
		r.Delete("/providers/{id}", s.handleDeleteProvider)

		// Logs
		r.Get("/logs", s.handleListLogs)
	})

	// Serve static files
	staticFS, err := fs.Sub(staticFiles, "static")
	if err != nil {
		logger.Error("failed to create static fs", "error", err)
	} else {
		r.Handle("/*", http.FileServer(http.FS(staticFS)))
	}

	s.server = &http.Server{
		Addr:         cfg.Server.HTTPAddr,
		Handler:      r,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
	}

	return s
}

// Start starts the HTTP server
func (s *Server) Start() error {
	s.logger.Info("starting HTTP server", "addr", s.server.Addr)
	return s.server.ListenAndServe()
}

// Shutdown gracefully shuts down the server
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("shutting down HTTP server")
	return s.server.Shutdown(ctx)
}

// Addr returns the server address
func (s *Server) Addr() string {
	return s.server.Addr
}
