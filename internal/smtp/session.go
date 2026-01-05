package smtp

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/deepwind/emailrelay/internal/database"
	"github.com/deepwind/emailrelay/internal/mail"
	"github.com/emersion/go-smtp"
)

// Session handles a single SMTP session
type Session struct {
	conn      *smtp.Conn
	auth      *Authenticator
	repo      *database.Repository
	handler   EmailHandler
	logger    *slog.Logger
	from      string
	to        []string
	authenticated bool
}

// EmailHandler is called when an email is received
type EmailHandler func(email *database.Email) error

// NewSession creates a new SMTP session
func NewSession(conn *smtp.Conn, auth *Authenticator, repo *database.Repository, handler EmailHandler, logger *slog.Logger) *Session {
	return &Session{
		conn:    conn,
		auth:    auth,
		repo:    repo,
		handler: handler,
		logger:  logger,
		to:      make([]string, 0),
	}
}

// AuthMechanisms returns supported authentication mechanisms
func (s *Session) AuthMechanisms() []string {
	if s.auth.HasUsers() {
		return []string{"PLAIN", "LOGIN"}
	}
	return nil
}

// Mail handles MAIL FROM command
func (s *Session) Mail(from string, opts *smtp.MailOptions) error {
	// Check if authentication is required
	if s.auth.IsRequired() && !s.authenticated {
		s.logger.Warn("mail rejected: not authenticated")
		return &smtp.SMTPError{
			Code:         530,
			EnhancedCode: smtp.EnhancedCode{5, 7, 0},
			Message:      "Authentication required",
		}
	}

	s.logger.Debug("mail from", "from", from)
	s.from = from
	return nil
}

// Rcpt handles RCPT TO command
func (s *Session) Rcpt(to string, opts *smtp.RcptOptions) error {
	s.logger.Debug("rcpt to", "to", to)
	s.to = append(s.to, to)
	return nil
}

// Data handles the email data
func (s *Session) Data(r io.Reader) error {
	// Read all data
	var buf bytes.Buffer
	size, err := io.Copy(&buf, r)
	if err != nil {
		s.logger.Error("failed to read email data", "error", err)
		return err
	}

	data := buf.Bytes()

	// Parse the email
	parsed, err := mail.Parse(data)
	if err != nil {
		s.logger.Error("failed to parse email", "error", err)
		// Still accept the email even if we can't parse it fully
	}

	// Create email record with safe access to parsed fields
	var messageID, subject string
	if parsed != nil {
		messageID = parsed.MessageID
		subject = parsed.Subject
	}
	if messageID == "" {
		// Generate a fallback message ID
		messageID = fmt.Sprintf("<%d@emailrelay>", time.Now().UnixNano())
	}

	email := &database.Email{
		MessageID: messageID,
		From:      s.from,
		To:        database.EncodeRecipients(s.to),
		Subject:   subject,
		RawData:   data,
		Size:      size,
		Status:    database.EmailStatusPending,
	}

	// Save to database
	if err := s.repo.CreateEmail(email); err != nil {
		s.logger.Error("failed to save email", "error", err)
		return &smtp.SMTPError{
			Code:         451,
			EnhancedCode: smtp.EnhancedCode{4, 3, 0},
			Message:      "Temporary error, please try again",
		}
	}

	s.logger.Info("email received",
		"id", email.ID,
		"message_id", email.MessageID,
		"from", email.From,
		"to", s.to,
		"subject", email.Subject,
		"size", size,
	)

	// Trigger async processing
	if s.handler != nil {
		go func() {
			if err := s.handler(email); err != nil {
				s.logger.Error("failed to process email", "id", email.ID, "error", err)
			}
		}()
	}

	return nil
}

// Reset resets the session state
func (s *Session) Reset() {
	s.from = ""
	s.to = make([]string, 0)
}

// Logout handles session logout
func (s *Session) Logout() error {
	return nil
}

// authSession handles the authentication process
type authSession struct {
	session  *Session
	mech     string
	username string
}

func (a *authSession) Next(response []byte) (challenge []byte, done bool, err error) {
	switch a.mech {
	case "PLAIN":
		return a.handlePlain(response)
	case "LOGIN":
		return a.handleLogin(response)
	default:
		return nil, false, &smtp.SMTPError{
			Code:         504,
			EnhancedCode: smtp.EnhancedCode{5, 5, 4},
			Message:      "Unsupported authentication mechanism",
		}
	}
}

func (a *authSession) handlePlain(response []byte) ([]byte, bool, error) {
	if len(response) == 0 {
		return nil, false, nil
	}

	// PLAIN format: \x00username\x00password
	parts := bytes.Split(response, []byte{0})
	if len(parts) != 3 {
		return nil, true, &smtp.SMTPError{
			Code:         535,
			EnhancedCode: smtp.EnhancedCode{5, 7, 8},
			Message:      "Invalid credentials format",
		}
	}

	username := string(parts[1])
	password := string(parts[2])

	if err := a.session.auth.Validate(username, password); err != nil {
		return nil, true, &smtp.SMTPError{
			Code:         535,
			EnhancedCode: smtp.EnhancedCode{5, 7, 8},
			Message:      "Authentication failed",
		}
	}

	a.session.authenticated = true
	return nil, true, nil
}

func (a *authSession) handleLogin(response []byte) ([]byte, bool, error) {
	if len(response) == 0 {
		return []byte("Username:"), false, nil
	}

	if a.username == "" {
		a.username = string(response)
		return []byte("Password:"), false, nil
	}

	password := string(response)
	if err := a.session.auth.Validate(a.username, password); err != nil {
		return nil, true, &smtp.SMTPError{
			Code:         535,
			EnhancedCode: smtp.EnhancedCode{5, 7, 8},
			Message:      "Authentication failed",
		}
	}

	a.session.authenticated = true
	return nil, true, nil
}
