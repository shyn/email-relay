package database

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// Repository provides database operations
type Repository struct {
	db *DB
}

// NewRepository creates a new repository instance
func NewRepository(db *DB) *Repository {
	return &Repository{db: db}
}

// EmailRepository

// CreateEmail creates a new email record
func (r *Repository) CreateEmail(email *Email) error {
	return r.db.Create(email).Error
}

// GetEmailByID retrieves an email by ID
func (r *Repository) GetEmailByID(id uint) (*Email, error) {
	var email Email
	if err := r.db.First(&email, id).Error; err != nil {
		return nil, err
	}
	return &email, nil
}

// GetEmailByMessageID retrieves an email by Message-ID
func (r *Repository) GetEmailByMessageID(messageID string) (*Email, error) {
	var email Email
	if err := r.db.Where("message_id = ?", messageID).First(&email).Error; err != nil {
		return nil, err
	}
	return &email, nil
}

// ListEmails retrieves emails with pagination and optional status filter
func (r *Repository) ListEmails(status string, limit, offset int) ([]Email, int64, error) {
	var emails []Email
	var total int64

	query := r.db.Model(&Email{})
	if status != "" {
		query = query.Where("status = ?", status)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := query.Order("created_at DESC").Limit(limit).Offset(offset).Find(&emails).Error; err != nil {
		return nil, 0, err
	}

	return emails, total, nil
}

// GetPendingEmails retrieves emails that need to be sent
func (r *Repository) GetPendingEmails(limit int) ([]Email, error) {
	var emails []Email
	err := r.db.Where("status IN ?", []EmailStatus{EmailStatusPending, EmailStatusRetry}).
		Order("created_at ASC").
		Limit(limit).
		Find(&emails).Error
	return emails, err
}

// UpdateEmailStatus updates the status of an email
func (r *Repository) UpdateEmailStatus(id uint, status EmailStatus, errMsg string) error {
	updates := map[string]interface{}{
		"status":     status,
		"error":      errMsg,
		"updated_at": time.Now(),
	}
	if status == EmailStatusSent {
		now := time.Now()
		updates["sent_at"] = &now
	}
	return r.db.Model(&Email{}).Where("id = ?", id).Updates(updates).Error
}

// IncrementRetryCount increments the retry count for an email and returns the new count
func (r *Repository) IncrementRetryCount(id uint) (int, error) {
	// First increment the count
	err := r.db.Model(&Email{}).Where("id = ?", id).
		UpdateColumn("retry_count", gorm.Expr("retry_count + ?", 1)).Error
	if err != nil {
		return 0, err
	}
	
	// Then get the new count
	var email Email
	if err := r.db.Select("retry_count").First(&email, id).Error; err != nil {
		return 0, err
	}
	return email.RetryCount, nil
}

// MarkEmailAsSending marks an email as currently being sent
func (r *Repository) MarkEmailAsSending(id uint, provider string) error {
	return r.db.Model(&Email{}).Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":   EmailStatusSending,
			"provider": provider,
		}).Error
}

// ProviderRepository

// CreateProvider creates a new provider
func (r *Repository) CreateProvider(provider *Provider) error {
	return r.db.Create(provider).Error
}

// GetProviderByID retrieves a provider by ID
func (r *Repository) GetProviderByID(id uint) (*Provider, error) {
	var provider Provider
	if err := r.db.First(&provider, id).Error; err != nil {
		return nil, err
	}
	return &provider, nil
}

// GetProviderByName retrieves a provider by name
func (r *Repository) GetProviderByName(name string) (*Provider, error) {
	var provider Provider
	if err := r.db.Where("name = ?", name).First(&provider).Error; err != nil {
		return nil, err
	}
	return &provider, nil
}

// ListProviders retrieves all providers
func (r *Repository) ListProviders() ([]Provider, error) {
	var providers []Provider
	err := r.db.Order("priority DESC, name ASC").Find(&providers).Error
	return providers, err
}

// ListEnabledProviders retrieves all enabled providers
func (r *Repository) ListEnabledProviders() ([]Provider, error) {
	var providers []Provider
	err := r.db.Where("enabled = ?", true).Order("priority DESC, name ASC").Find(&providers).Error
	return providers, err
}

// UpdateProvider updates a provider
func (r *Repository) UpdateProvider(provider *Provider) error {
	return r.db.Save(provider).Error
}

// DeleteProvider deletes a provider
func (r *Repository) DeleteProvider(id uint) error {
	return r.db.Delete(&Provider{}, id).Error
}

// DeliveryLog Repository

// CreateDeliveryLog creates a new delivery log entry
func (r *Repository) CreateDeliveryLog(log *DeliveryLog) error {
	return r.db.Create(log).Error
}

// ListDeliveryLogs retrieves delivery logs with pagination
func (r *Repository) ListDeliveryLogs(emailID uint, limit, offset int) ([]DeliveryLog, int64, error) {
	var logs []DeliveryLog
	var total int64

	query := r.db.Model(&DeliveryLog{})
	if emailID > 0 {
		query = query.Where("email_id = ?", emailID)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := query.Order("created_at DESC").Limit(limit).Offset(offset).Find(&logs).Error; err != nil {
		return nil, 0, err
	}

	return logs, total, nil
}

// Statistics

// Stats holds email statistics
type Stats struct {
	TotalEmails    int64            `json:"total_emails"`
	PendingEmails  int64            `json:"pending_emails"`  // pending + sending
	SentEmails     int64            `json:"sent_emails"`
	FailedEmails   int64            `json:"failed_emails"`   // permanently failed
	RetryEmails    int64            `json:"retry_emails"`    // failed but will retry
	TodayEmails    int64            `json:"today_emails"`
	TodaySent      int64            `json:"today_sent"`
	TodayFailed    int64            `json:"today_failed"`    // failed + retry
	ByProvider     map[string]int64 `json:"by_provider"`
}

// GetStats retrieves email statistics
func (r *Repository) GetStats() (*Stats, error) {
	stats := &Stats{
		ByProvider: make(map[string]int64),
	}

	// Total counts
	r.db.Model(&Email{}).Count(&stats.TotalEmails)
	
	// Pending includes both "pending" and "sending" status
	r.db.Model(&Email{}).Where("status IN ?", []EmailStatus{EmailStatusPending, EmailStatusSending}).Count(&stats.PendingEmails)
	
	r.db.Model(&Email{}).Where("status = ?", EmailStatusSent).Count(&stats.SentEmails)
	r.db.Model(&Email{}).Where("status = ?", EmailStatusFailed).Count(&stats.FailedEmails)
	r.db.Model(&Email{}).Where("status = ?", EmailStatusRetry).Count(&stats.RetryEmails)

	// Today's counts
	today := time.Now().Truncate(24 * time.Hour)
	r.db.Model(&Email{}).Where("created_at >= ?", today).Count(&stats.TodayEmails)
	r.db.Model(&Email{}).Where("created_at >= ? AND status = ?", today, EmailStatusSent).Count(&stats.TodaySent)
	// TodayFailed includes both "failed" and "retry" status
	r.db.Model(&Email{}).Where("created_at >= ? AND status IN ?", today, []EmailStatus{EmailStatusFailed, EmailStatusRetry}).Count(&stats.TodayFailed)

	// By provider
	var providerStats []struct {
		Provider string
		Count    int64
	}
	r.db.Model(&Email{}).
		Select("provider, count(*) as count").
		Where("provider != ''").
		Group("provider").
		Scan(&providerStats)

	for _, ps := range providerStats {
		stats.ByProvider[ps.Provider] = ps.Count
	}

	return stats, nil
}

// Utility functions

// ParseRecipients parses the JSON array of recipients
func ParseRecipients(to string) ([]string, error) {
	var recipients []string
	if err := json.Unmarshal([]byte(to), &recipients); err != nil {
		// Try as single recipient
		return []string{to}, nil
	}
	return recipients, nil
}

// EncodeRecipients encodes recipients as JSON array
func EncodeRecipients(recipients []string) string {
	data, _ := json.Marshal(recipients)
	return string(data)
}
