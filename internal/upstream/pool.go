package upstream

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/smtp"
	"sync"
	"time"

	"github.com/deepwind/emailrelay/internal/config"
)

// unencryptedAuth is an smtp.Auth that allows PLAIN auth over unencrypted connections.
// Go's smtp.PlainAuth refuses to send credentials over unencrypted connections for security,
// but for internal servers (SkipStartTLS), we need to allow this.
type unencryptedAuth struct {
	identity, username, password, host string
}

func (a *unencryptedAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	resp := []byte(a.identity + "\x00" + a.username + "\x00" + a.password)
	return "PLAIN", resp, nil
}

func (a *unencryptedAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		return nil, errors.New("unexpected server challenge")
	}
	return nil, nil
}


// TLSMode defines how TLS is used for SMTP connections
type TLSMode int

const (
	// TLSModeNone - Plain text, no TLS (SkipStartTLS)
	TLSModeNone TLSMode = iota
	// TLSModeSTARTTLS - Upgrade connection via STARTTLS (port 587)
	TLSModeSTARTTLS
	// TLSModeDirect - Direct TLS connection (port 465)
	TLSModeDirect
)

// smtpConn wraps an SMTP client connection
type smtpConn struct {
	client       *smtp.Client
	lastActivity time.Time
	inUse        bool
}

// Pool is a custom SMTP connection pool supporting all TLS modes
type Pool struct {
	name      string
	config    config.ProviderConfig
	logger    *slog.Logger
	tlsMode   TLSMode
	tlsConfig *tls.Config

	mu          sync.Mutex
	connections []*smtpConn
	maxConns    int
	idleTimeout time.Duration
	dialTimeout time.Duration

	closed   bool
	closedMu sync.RWMutex

	// Background sweeper
	stopSweep chan struct{}
}

// PoolConfig holds pool configuration
type PoolConfig struct {
	MaxConns    int
	IdleTimeout time.Duration
	DialTimeout time.Duration
}

// NewPool creates a new SMTP connection pool for a provider
func NewPool(cfg config.ProviderConfig, logger *slog.Logger) (*Pool, error) {
	poolSize := cfg.PoolSize
	if poolSize <= 0 {
		poolSize = 5
	}

	// Determine TLS mode
	var tlsMode TLSMode
	var tlsConfig *tls.Config

	if cfg.UseTLS {
		tlsMode = TLSModeDirect
		tlsConfig = &tls.Config{
			ServerName: cfg.Host,
			MinVersion: tls.VersionTLS12,
		}
	} else if cfg.SkipStartTLS {
		tlsMode = TLSModeNone
	} else {
		tlsMode = TLSModeSTARTTLS
		tlsConfig = &tls.Config{
			ServerName: cfg.Host,
			MinVersion: tls.VersionTLS12,
		}
	}

	p := &Pool{
		name:        cfg.Name,
		config:      cfg,
		logger:      logger,
		tlsMode:     tlsMode,
		tlsConfig:   tlsConfig,
		connections: make([]*smtpConn, 0, poolSize),
		maxConns:    poolSize,
		idleTimeout: 5 * time.Minute,
		dialTimeout: 30 * time.Second,
		stopSweep:   make(chan struct{}),
	}

	// Start idle connection sweeper
	go p.sweepIdleConnections()

	modeStr := map[TLSMode]string{
		TLSModeNone:     "plain (no TLS)",
		TLSModeSTARTTLS: "STARTTLS",
		TLSModeDirect:   "direct TLS",
	}

	logger.Info("created SMTP connection pool",
		"provider", cfg.Name,
		"host", cfg.Host,
		"port", cfg.Port,
		"pool_size", poolSize,
		"tls_mode", modeStr[tlsMode],
	)

	return p, nil
}

// Send sends an email through the pool
func (p *Pool) Send(from string, to []string, data []byte) error {
	p.closedMu.RLock()
	if p.closed {
		p.closedMu.RUnlock()
		return errors.New("pool is closed")
	}
	p.closedMu.RUnlock()

	// Get or create a connection
	conn, err := p.getConnection()
	if err != nil {
		return fmt.Errorf("failed to get connection: %w", err)
	}

	// Send the email
	sendErr := p.sendMail(conn, from, to, data)

	// Return connection to pool or discard if error
	p.returnConnection(conn, sendErr)

	return sendErr
}

// getConnection gets an available connection or creates a new one
func (p *Pool) getConnection() (*smtpConn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// First, try to find an idle connection
	for _, conn := range p.connections {
		if !conn.inUse {
			// Check if connection is still alive
			if p.isConnectionHealthy(conn) {
				conn.inUse = true
				conn.lastActivity = time.Now()
				return conn, nil
			}
			// Connection is dead, remove it
			p.removeConnectionLocked(conn)
		}
	}

	// No idle connection available, create new one if under limit
	if len(p.connections) < p.maxConns {
		conn, err := p.dial()
		if err != nil {
			return nil, err
		}
		conn.inUse = true
		p.connections = append(p.connections, conn)
		return conn, nil
	}

	// Pool is full, wait and retry (simple approach: create new connection anyway)
	// In production, you might want to implement a wait queue
	conn, err := p.dial()
	if err != nil {
		return nil, err
	}
	conn.inUse = true
	// Don't add to pool since we're over limit - it will be discarded after use
	return conn, nil
}

// returnConnection returns a connection to the pool
func (p *Pool) returnConnection(conn *smtpConn, sendErr error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	conn.inUse = false
	conn.lastActivity = time.Now()

	// If there was an error, close and remove the connection
	if sendErr != nil {
		p.closeAndRemoveConnectionLocked(conn)
		return
	}

	// Check if this connection is in our pool
	found := false
	for _, c := range p.connections {
		if c == conn {
			found = true
			break
		}
	}

	// If not in pool (was overflow), close it
	if !found {
		p.closeConnectionLocked(conn)
	}
}

// dial creates a new SMTP connection
func (p *Pool) dial() (*smtpConn, error) {
	addr := fmt.Sprintf("%s:%d", p.config.Host, p.config.Port)
	var netConn net.Conn
	var err error

	switch p.tlsMode {
	case TLSModeDirect:
		// Direct TLS connection
		dialer := &net.Dialer{Timeout: p.dialTimeout}
		netConn, err = tls.DialWithDialer(dialer, "tcp", addr, p.tlsConfig)
		if err != nil {
			return nil, fmt.Errorf("TLS dial failed: %w", err)
		}

	case TLSModeSTARTTLS, TLSModeNone:
		// Plain connection (may upgrade to STARTTLS later)
		netConn, err = net.DialTimeout("tcp", addr, p.dialTimeout)
		if err != nil {
			return nil, fmt.Errorf("dial failed: %w", err)
		}
	}

	// Create SMTP client
	client, err := smtp.NewClient(netConn, p.config.Host)
	if err != nil {
		netConn.Close()
		return nil, fmt.Errorf("SMTP client creation failed: %w", err)
	}

	// Send EHLO
	if err := client.Hello("localhost"); err != nil {
		client.Close()
		return nil, fmt.Errorf("EHLO failed: %w", err)
	}

	// Upgrade to STARTTLS if required
	if p.tlsMode == TLSModeSTARTTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			client.Close()
			return nil, errors.New("SMTP STARTTLS extension not supported by server")
		}
		if err := client.StartTLS(p.tlsConfig); err != nil {
			client.Close()
			return nil, fmt.Errorf("STARTTLS failed: %w", err)
		}
	}

	// Authenticate if credentials provided
	if p.config.Username != "" {
		var auth smtp.Auth
		if p.tlsMode == TLSModeNone {
			// Use custom auth that allows unencrypted connections (for internal servers)
			auth = &unencryptedAuth{
				identity: "",
				username: p.config.Username,
				password: p.config.Password,
				host:     p.config.Host,
			}
		} else {
			// Use standard PlainAuth for encrypted connections
			auth = smtp.PlainAuth("", p.config.Username, p.config.Password, p.config.Host)
		}
		if err := client.Auth(auth); err != nil {
			client.Close()
			return nil, fmt.Errorf("authentication failed: %w", err)
		}
	}

	return &smtpConn{
		client:       client,
		lastActivity: time.Now(),
	}, nil
}

// sendMail sends an email through the connection
func (p *Pool) sendMail(conn *smtpConn, from string, to []string, data []byte) error {
	// Set sender
	if err := conn.client.Mail(from); err != nil {
		return fmt.Errorf("MAIL FROM failed: %w", err)
	}

	// Set recipients
	for _, recipient := range to {
		if err := conn.client.Rcpt(recipient); err != nil {
			return fmt.Errorf("RCPT TO failed for %s: %w", recipient, err)
		}
	}

	// Send data
	writer, err := conn.client.Data()
	if err != nil {
		return fmt.Errorf("DATA command failed: %w", err)
	}

	if _, err := writer.Write(data); err != nil {
		return fmt.Errorf("failed to write message data: %w", err)
	}

	if err := writer.Close(); err != nil {
		return fmt.Errorf("failed to finalize message: %w", err)
	}

	// Reset connection for reuse
	if err := conn.client.Reset(); err != nil {
		return fmt.Errorf("RSET failed: %w", err)
	}

	return nil
}

// isConnectionHealthy checks if a connection is still alive
func (p *Pool) isConnectionHealthy(conn *smtpConn) bool {
	// Check idle timeout
	if time.Since(conn.lastActivity) > p.idleTimeout {
		return false
	}

	// Send NOOP to check connection
	if err := conn.client.Noop(); err != nil {
		return false
	}

	return true
}

// sweepIdleConnections periodically closes idle connections
func (p *Pool) sweepIdleConnections() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-p.stopSweep:
			return
		case <-ticker.C:
			p.cleanIdleConnections()
		}
	}
}

// cleanIdleConnections removes connections that have been idle too long
func (p *Pool) cleanIdleConnections() {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := time.Now()
	keepConns := make([]*smtpConn, 0, len(p.connections))

	for _, conn := range p.connections {
		if !conn.inUse && now.Sub(conn.lastActivity) > p.idleTimeout {
			// Close idle connection
			p.closeConnectionLocked(conn)
			p.logger.Debug("closed idle connection", "provider", p.name)
		} else {
			keepConns = append(keepConns, conn)
		}
	}

	p.connections = keepConns
}

// removeConnectionLocked removes a connection from the pool (must hold lock)
func (p *Pool) removeConnectionLocked(target *smtpConn) {
	for i, conn := range p.connections {
		if conn == target {
			p.connections = append(p.connections[:i], p.connections[i+1:]...)
			return
		}
	}
}

// closeConnectionLocked closes a connection (must hold lock)
func (p *Pool) closeConnectionLocked(conn *smtpConn) {
	if conn.client != nil {
		conn.client.Quit()
	}
}

// closeAndRemoveConnectionLocked closes and removes a connection (must hold lock)
func (p *Pool) closeAndRemoveConnectionLocked(conn *smtpConn) {
	p.closeConnectionLocked(conn)
	p.removeConnectionLocked(conn)
}

// Close closes all connections and the pool
func (p *Pool) Close() {
	p.closedMu.Lock()
	if p.closed {
		p.closedMu.Unlock()
		return
	}
	p.closed = true
	p.closedMu.Unlock()

	// Stop sweeper
	close(p.stopSweep)

	// Close all connections
	p.mu.Lock()
	for _, conn := range p.connections {
		p.closeConnectionLocked(conn)
	}
	p.connections = nil
	p.mu.Unlock()

	p.logger.Info("closed connection pool", "provider", p.name)
}

// Name returns the pool name
func (p *Pool) Name() string {
	return p.name
}

// Config returns the pool configuration
func (p *Pool) Config() config.ProviderConfig {
	return p.config
}

// IsClosed returns whether the pool is closed
func (p *Pool) IsClosed() bool {
	p.closedMu.RLock()
	defer p.closedMu.RUnlock()
	return p.closed
}

// Stats returns pool statistics
func (p *Pool) Stats() PoolStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	active := 0
	idle := 0
	for _, conn := range p.connections {
		if conn.inUse {
			active++
		} else {
			idle++
		}
	}

	return PoolStats{
		TotalConnections:  len(p.connections),
		ActiveConnections: active,
		IdleConnections:   idle,
		MaxConnections:    p.maxConns,
	}
}

// PoolStats holds pool statistics
type PoolStats struct {
	TotalConnections  int `json:"total_connections"`
	ActiveConnections int `json:"active_connections"`
	IdleConnections   int `json:"idle_connections"`
	MaxConnections    int `json:"max_connections"`
}
