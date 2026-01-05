package smtp

import (
	"errors"
	"log/slog"

	"github.com/deepwind/emailrelay/internal/config"
)

// Authenticator handles SMTP authentication
type Authenticator struct {
	users    map[string]string
	required bool
	logger   *slog.Logger
}

// NewAuthenticator creates a new authenticator from config
func NewAuthenticator(cfg *config.AuthConfig, required bool, logger *slog.Logger) *Authenticator {
	users := make(map[string]string)
	for _, u := range cfg.Users {
		users[u.Username] = u.Password
	}

	return &Authenticator{
		users:    users,
		required: required,
		logger:   logger,
	}
}

// Validate checks if the username and password are valid
func (a *Authenticator) Validate(username, password string) error {
	if !a.required && len(a.users) == 0 {
		// Auth not required and no users configured
		return nil
	}

	expectedPassword, ok := a.users[username]
	if !ok {
		a.logger.Warn("authentication failed: unknown user", "username", username)
		return errors.New("invalid credentials")
	}

	if expectedPassword != password {
		a.logger.Warn("authentication failed: wrong password", "username", username)
		return errors.New("invalid credentials")
	}

	a.logger.Debug("authentication successful", "username", username)
	return nil
}

// IsRequired returns whether authentication is required
func (a *Authenticator) IsRequired() bool {
	return a.required
}

// HasUsers returns whether any users are configured
func (a *Authenticator) HasUsers() bool {
	return len(a.users) > 0
}
