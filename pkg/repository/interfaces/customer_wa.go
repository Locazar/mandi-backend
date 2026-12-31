package interfaces

import (
	"context"

	"github.com/rohit221990/mandi-backend/pkg/domain"
)

// CustomerWARepository fetches customers for WhatsApp marketing sends and logs
// the results.
type CustomerWARepository interface {
	// ListCustomers returns registered users who have a non-empty, verified
	// phone number. search filters on first_name, last_name, or phone (case-
	// insensitive prefix / contains). Pass search="" and limit=0 for all.
	ListCustomers(ctx context.Context, search string, limit, offset int) ([]domain.CustomerWACandidate, int64, error)

	// PhonesSentToday returns a set of phone numbers that already received a
	// customer-whatsapp message today.
	PhonesSentToday(ctx context.Context, phones []string) (map[string]bool, error)

	// SaveLog persists a send result row.
	SaveLog(ctx context.Context, entry *domain.CustomerWALog) error

	// ListLogs returns recent send log rows, newest first.
	ListLogs(ctx context.Context, limit int) ([]domain.CustomerWALog, error)

	// SentPhones returns every number that was successfully sent the given
	// template (all templates when empty), with the last send time and count.
	SentPhones(ctx context.Context, templateName string) ([]domain.CustomerWASentPhone, error)
}
