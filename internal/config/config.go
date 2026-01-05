package config

import (
	"fmt"
	"time"

	"github.com/spf13/viper"
)

// Config holds all application configuration
type Config struct {
	Server   ServerConfig   `mapstructure:"server"`
	Auth     AuthConfig     `mapstructure:"auth"`
	Database DatabaseConfig `mapstructure:"database"`
	Upstream UpstreamConfig `mapstructure:"upstream"`
	Admin    AdminConfig    `mapstructure:"admin"`
}

// ServerConfig holds SMTP and HTTP server settings
type ServerConfig struct {
	SMTPAddr          string        `mapstructure:"smtp_addr"`
	HTTPAddr          string        `mapstructure:"http_addr"`
	Domain            string        `mapstructure:"domain"`
	MaxMessageBytes   int           `mapstructure:"max_message_bytes"`
	MaxRecipients     int           `mapstructure:"max_recipients"`
	ReadTimeout       time.Duration `mapstructure:"read_timeout"`
	WriteTimeout      time.Duration `mapstructure:"write_timeout"`
	AuthRequired      bool          `mapstructure:"auth_required"`
	AllowInsecureAuth bool          `mapstructure:"allow_insecure_auth"`
}

// AuthConfig holds authentication settings
type AuthConfig struct {
	Users []UserCredential `mapstructure:"users"`
}

// UserCredential represents a single user's credentials
type UserCredential struct {
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
}

// DatabaseConfig holds database settings
type DatabaseConfig struct {
	Path string `mapstructure:"path"`
}

// UpstreamConfig holds upstream provider settings
type UpstreamConfig struct {
	DefaultProvider string               `mapstructure:"default_provider"`
	MaxRetries      int                  `mapstructure:"max_retries"`
	RetryBaseDelay  time.Duration        `mapstructure:"retry_base_delay"`
	RetryMaxDelay   time.Duration        `mapstructure:"retry_max_delay"`
	CircuitBreaker  CircuitBreakerConfig `mapstructure:"circuit_breaker"`
	Providers       []ProviderConfig     `mapstructure:"providers"`
}

// CircuitBreakerConfig holds circuit breaker settings
type CircuitBreakerConfig struct {
	FailureThreshold int           `mapstructure:"failure_threshold"`
	RecoveryTimeout  time.Duration `mapstructure:"recovery_timeout"`
}

// ProviderConfig holds a single upstream provider configuration
type ProviderConfig struct {
	Name         string `mapstructure:"name"`
	Host         string `mapstructure:"host"`
	Port         int    `mapstructure:"port"`
	Username     string `mapstructure:"username"`
	Password     string `mapstructure:"password"`
	UseTLS       bool   `mapstructure:"use_tls"`        // Use direct TLS (port 465)
	SkipStartTLS bool   `mapstructure:"skip_starttls"` // Skip STARTTLS for plain connections
	PoolSize     int    `mapstructure:"pool_size"`
	Enabled      bool   `mapstructure:"enabled"`
}

// AdminConfig holds web admin settings
type AdminConfig struct {
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
}

// Load reads configuration from file and environment variables
func Load(configPath string) (*Config, error) {
	v := viper.New()

	// Set defaults
	v.SetDefault("server.smtp_addr", ":2525")
	v.SetDefault("server.http_addr", ":8080")
	v.SetDefault("server.domain", "localhost")
	v.SetDefault("server.max_message_bytes", 10*1024*1024) // 10MB
	v.SetDefault("server.max_recipients", 100)
	v.SetDefault("server.read_timeout", "60s")
	v.SetDefault("server.write_timeout", "60s")
	v.SetDefault("server.auth_required", false)
	v.SetDefault("server.allow_insecure_auth", true)

	v.SetDefault("database.path", "./emailrelay.db")

	v.SetDefault("upstream.max_retries", 3)
	v.SetDefault("upstream.retry_base_delay", "1s")
	v.SetDefault("upstream.retry_max_delay", "30s")
	v.SetDefault("upstream.circuit_breaker.failure_threshold", 5)
	v.SetDefault("upstream.circuit_breaker.recovery_timeout", "60s")

	v.SetDefault("admin.username", "admin")
	v.SetDefault("admin.password", "admin123")

	// Read config file
	if configPath != "" {
		v.SetConfigFile(configPath)
	} else {
		v.SetConfigName("config")
		v.SetConfigType("yaml")
		v.AddConfigPath(".")
		v.AddConfigPath("/etc/emailrelay/")
	}

	// Read environment variables
	v.SetEnvPrefix("EMAILRELAY")
	v.AutomaticEnv()

	if err := v.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return nil, fmt.Errorf("failed to read config: %w", err)
		}
		// Config file not found, use defaults
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	return &cfg, nil
}
