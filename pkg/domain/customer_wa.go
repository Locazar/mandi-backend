package domain

import (
	"strings"
	"time"
)

// CustomerWACandidate is a registered user (customer) with a phone number,
// returned by the customer WhatsApp sender's listing endpoint.
type CustomerWACandidate struct {
	UserID    string `json:"user_id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Phone     string `json:"phone"`
}

// FullName returns the customer's display name, falling back to "Customer".
func (c CustomerWACandidate) FullName() string {
	name := strings.TrimSpace(c.FirstName + " " + c.LastName)
	if name == "" {
		return "Customer"
	}
	return name
}

// CustomerWALog records one WhatsApp template send to a customer.
type CustomerWALog struct {
	ID           uint      `json:"id"            gorm:"primaryKey;autoIncrement"`
	UserID       string    `json:"user_id"       gorm:"index"`
	Name         string    `json:"name"`
	Phone        string    `json:"phone"`
	TemplateName string    `json:"template_name"`
	Language     string    `json:"language"`
	Status       string    `json:"status"` // sent | failed | skipped
	MessageID    string    `json:"message_id"`
	Error        string    `json:"error"`
	SentBy       string    `json:"sent_by"`
	SentDate     string    `json:"sent_date" gorm:"index"`
	CreatedAt    time.Time `json:"created_at"`
}

func (CustomerWALog) TableName() string { return "customer_wa_logs" }

// CustomerWASentPhone is one number that has already received a template
// message, with when it last did and how many times.
type CustomerWASentPhone struct {
	Phone    string    `json:"phone"`
	LastSent time.Time `json:"last_sent"`
	Times    int       `json:"times"`
}
