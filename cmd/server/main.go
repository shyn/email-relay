package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/deepwind/emailrelay/internal/config"
	"github.com/deepwind/emailrelay/internal/database"
	smtpserver "github.com/deepwind/emailrelay/internal/smtp"
	"github.com/deepwind/emailrelay/internal/upstream"
	"github.com/deepwind/emailrelay/internal/web"
)

func main() {
	// Parse flags
	configPath := flag.String("config", "", "Path to config file")
	flag.Parse()

	// Setup logger
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))
	slog.SetDefault(logger)

	logger.Info("starting Email Relay Service")

	// Load configuration
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	// Initialize database
	db, err := database.New(cfg.Database.Path)
	if err != nil {
		logger.Error("failed to initialize database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	repo := database.NewRepository(db)

	// Initialize upstream manager
	manager, err := upstream.NewManager(cfg.Upstream, repo, logger.With("component", "upstream"))
	if err != nil {
		logger.Error("failed to initialize upstream manager", "error", err)
		os.Exit(1)
	}
	defer manager.Close()
	// Start retry worker
	manager.StartRetryWorker()

	// Email handler - sends to upstream
	emailHandler := func(email *database.Email) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		return manager.Send(ctx, email)
	}

	// Initialize SMTP server
	smtpServer := smtpserver.NewServer(cfg, repo, emailHandler, logger.With("component", "smtp"))

	// Initialize HTTP server
	httpServer := web.NewServer(cfg, repo, manager, logger.With("component", "web"))

	// Start servers in goroutines
	errChan := make(chan error, 2)

	go func() {
		if err := smtpServer.Start(); err != nil {
			errChan <- err
		}
	}()

	go func() {
		if err := httpServer.Start(); err != nil {
			errChan <- err
		}
	}()

	// Wait for interrupt signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errChan:
		logger.Error("server error", "error", err)
	case sig := <-sigChan:
		logger.Info("received signal, shutting down", "signal", sig)
	}

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := smtpServer.Shutdown(ctx); err != nil {
		logger.Error("smtp server shutdown error", "error", err)
	}

	if err := httpServer.Shutdown(ctx); err != nil {
		logger.Error("http server shutdown error", "error", err)
	}

	logger.Info("Email Relay Service stopped")
}
