package domain

import "time"

type SubscriptionExpiredNudgeSettings struct {
	ID            string    `json:"-" gorm:"primaryKey;type:varchar(16)"`
	Enabled       bool      `json:"enabled" gorm:"not null;default:false"`
	FireHourIST   int       `json:"fire_hour_ist" gorm:"not null;default:9"`
	FireMinuteIST int       `json:"fire_minute_ist" gorm:"not null;default:0"`
	UpdatedAt     time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

const SubscriptionExpiredNudgeSettingsID = "default"

type SubscriptionExpiredNudgeTemplate struct {
	ID        string    `json:"-" gorm:"primaryKey;type:varchar(16)"`
	Title     string    `json:"title" gorm:"type:varchar(200);not null"`
	Body      string    `json:"body" gorm:"type:text;not null"`
	ImageURL  string    `json:"image_url" gorm:"type:text"`
	Route     string    `json:"route" gorm:"type:varchar(200)"`
	UpdatedAt time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

const SubscriptionExpiredNudgeTemplateID = "default"

type SubscriptionExpiredNudgeCandidate struct {
	UserID    string    `json:"user_id"`
	ShopName  string    `json:"shop_name"`
	OwnerName string    `json:"owner_name"`
	EndDate   time.Time `json:"end_date"`
}

// SubscriptionExpiredNudgeSent is the idempotency ledger: one notification
// per user per calendar day so the daily ticker never double-sends.
type SubscriptionExpiredNudgeSent struct {
	UserID   string    `json:"user_id" gorm:"primaryKey;type:varchar(32)"`
	SentDate string    `json:"sent_date" gorm:"primaryKey;type:char(10)"` // YYYY-MM-DD
	SentAt   time.Time `json:"sent_at" gorm:"autoCreateTime"`
}

// SubscriptionExpiredWALog is the audit trail of WhatsApp template messages
// sent to sellers from admin-portal → Subscription Expiry Notifications →
// WhatsApp. One row per attempted recipient (sent, failed or skipped). It also
// backs the "don't message the same seller twice in one day" guard.
type SubscriptionExpiredWALog struct {
	ID           uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID       string    `json:"user_id" gorm:"type:varchar(32);index"`
	ShopName     string    `json:"shop_name" gorm:"type:varchar(255)"`
	Phone        string    `json:"phone" gorm:"type:varchar(20);index"`
	TemplateName string    `json:"template_name" gorm:"type:varchar(120)"`
	Language     string    `json:"language" gorm:"type:varchar(10)"`
	Status       string    `json:"status" gorm:"type:varchar(16)"` // sent | failed | skipped
	MessageID    string    `json:"message_id" gorm:"type:varchar(128)"`
	Error        string    `json:"error" gorm:"type:text"`
	SentDate     string    `json:"sent_date" gorm:"type:char(10);index"` // YYYY-MM-DD (server local date)
	SentBy       string    `json:"sent_by" gorm:"type:varchar(64)"`
	CreatedAt    time.Time `json:"created_at" gorm:"autoCreateTime"`
}

// SubscriptionExpiredWARecipient is a seller resolved from shop_details for a
// WhatsApp send: contact details plus the latest subscription end date.
type SubscriptionExpiredWARecipient struct {
	UserID    string     `json:"user_id"`
	ShopName  string     `json:"shop_name"`
	OwnerName string     `json:"owner_name"`
	City      string     `json:"city"`
	Phone     string     `json:"phone"`
	EndDate   *time.Time `json:"end_date"`
}
