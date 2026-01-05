package smtp

import (
	"context"
	"log/slog"
	"time"

	"github.com/deepwind/emailrelay/internal/config"
	"github.com/deepwind/emailrelay/internal/database"
	"github.com/emersion/go-smtp"
)

// Server wraps the SMTP server
type Server struct {
	server  *smtp.Server
	backend *Backend
	logger  *slog.Logger
}

// Backend implements smtp.Backend
type Backend struct {
	auth    *Authenticator
	repo    *database.Repository
	handler EmailHandler
	logger  *slog.Logger
}

// NewServer creates a new SMTP server
func NewServer(cfg *config.Config, repo *database.Repository, handler EmailHandler, logger *slog.Logger) *Server {
	auth := NewAuthenticator(&cfg.Auth, cfg.Server.AuthRequired, logger)

	backend := &Backend{
		auth:    auth,
		repo:    repo,
		handler: handler,
		logger:  logger,
	}

	s := smtp.NewServer(backend)
	s.Addr = cfg.Server.SMTPAddr
	s.Domain = cfg.Server.Domain
	s.ReadTimeout = cfg.Server.ReadTimeout
	s.WriteTimeout = cfg.Server.WriteTimeout
	s.MaxMessageBytes = int64(cfg.Server.MaxMessageBytes)
	s.MaxRecipients = cfg.Server.MaxRecipients
	s.AllowInsecureAuth = cfg.Server.AllowInsecureAuth

	return &Server{
		server:  s,
		backend: backend,
		logger:  logger,
	}
}

// NewSession creates a new SMTP session (implements smtp.Backend)
func (b *Backend) NewSession(c *smtp.Conn) (smtp.Session, error) {
	b.logger.Debug("new session", "remote", c.Conn().RemoteAddr())
	return NewSession(c, b.auth, b.repo, b.handler, b.logger), nil
}

// Start starts the SMTP server
func (s *Server) Start() error {
	s.logger.Info("starting SMTP server", "addr", s.server.Addr)
	return s.server.ListenAndServe()
}

// Shutdown gracefully shuts down the server
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("shutting down SMTP server")
	
	// Create a deadline context if not provided
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}

	return s.server.Shutdown(ctx)
}

// Addr returns the server address
func (s *Server) Addr() string {
	return s.server.Addr
}
