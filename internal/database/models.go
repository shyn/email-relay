package database

import (
	"time"

	"gorm.io/gorm"
)

// Email represents an email message in the queue
type Email struct {
	ID         uint           `gorm:"primarykey" json:"id"`
	MessageID  string         `gorm:"uniqueIndex;size:255" json:"message_id"`
	From       string         `gorm:"size:255;index" json:"from"`
	To         string         `gorm:"type:text" json:"to"` // JSON array of recipients
	Subject    string         `gorm:"size:1000" json:"subject"`
	RawData    []byte         `gorm:"type:blob" json:"-"`
	Size       int64          `json:"size"`
	Status     EmailStatus    `gorm:"size:20;index" json:"status"`
	RetryCount int            `json:"retry_count"`
	Provider   string         `gorm:"size:100" json:"provider"`
	Error      string         `gorm:"type:text" json:"error,omitempty"`
	CreatedAt  time.Time      `gorm:"index" json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
	SentAt     *time.Time     `json:"sent_at,omitempty"`
	DeletedAt  gorm.DeletedAt `gorm:"index" json:"-"`
}

// EmailStatus represents the delivery status of an email
type EmailStatus string

const (
	EmailStatusPending EmailStatus = "pending"
	EmailStatusSending EmailStatus = "sending"
	EmailStatusSent    EmailStatus = "sent"
	EmailStatusFailed  EmailStatus = "failed"
	EmailStatusRetry   EmailStatus = "retry"
)

// Provider represents an upstream email provider configuration
type Provider struct {
	ID           uint      `gorm:"primarykey" json:"id"`
	Name         string    `gorm:"uniqueIndex;size:100" json:"name"`
	Host         string    `gorm:"size:255" json:"host"`
	Port         int       `json:"port"`
	Username     string    `gorm:"size:255" json:"username"`
	Password     string    `gorm:"size:255" json:"-"`
	UseTLS       bool      `json:"use_tls"`
	SkipStartTLS bool      `json:"skip_starttls"`
	PoolSize     int       `json:"pool_size"`
	Enabled      bool      `gorm:"index" json:"enabled"`
	Priority     int       `gorm:"default:0" json:"priority"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// DeliveryLog represents a delivery attempt log entry
type DeliveryLog struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	EmailID   uint      `gorm:"index" json:"email_id"`
	Provider  string    `gorm:"size:100;index" json:"provider"`
	Status    string    `gorm:"size:20" json:"status"`
	Error     string    `gorm:"type:text" json:"error,omitempty"`
	Duration  int64     `json:"duration_ms"` // milliseconds
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

// TableName returns the table name for Email
func (Email) TableName() string {
	return "emails"
}

// TableName returns the table name for Provider
func (Provider) TableName() string {
	return "providers"
}

// TableName returns the table name for DeliveryLog
func (DeliveryLog) TableName() string {
	return "delivery_logs"
}
