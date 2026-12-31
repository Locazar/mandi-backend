package interfaces

import (
	"context"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
)

const CustomerWAMaxBatch = 50

// DirectPhone is a single phone+name entry used when sending from a CSV
// (no DB lookup required).
type DirectPhone struct {
	Phone string
	Name  string
}

// CustomerWASendRequest is the payload for a customer WhatsApp batch send.
type CustomerWASendRequest struct {
	UserIDs      []string
	DirectPhones []DirectPhone // bypass DB lookup; used by CSV broadcast
	TestPhone    string
	TemplateName string
	Language     string
	HeaderImage  string
	Params       []string // template body values; may contain {{owner_name}} tokens
	ResendToday  bool
	DryRun       bool
	SentBy       string
}

// CustomerWASendItem is the per-recipient result.
type CustomerWASendItem struct {
	UserID  string `json:"user_id"`
	Name    string `json:"name"`
	Phone   string `json:"phone"`
	Status  string `json:"status"`
	MsgID   string `json:"message_id,omitempty"`
	Error   string `json:"error,omitempty"`
}

// CustomerWASendResult aggregates the batch outcome.
type CustomerWASendResult struct {
	Sent    int                  `json:"sent"`
	Failed  int                  `json:"failed"`
	Skipped int                  `json:"skipped"`
	Items   []CustomerWASendItem `json:"items"`
}

// CustomerWAUseCase orchestrates customer WhatsApp template sends.
type CustomerWAUseCase interface {
	ListCustomers(ctx context.Context, search string, limit, offset int) ([]domain.CustomerWACandidate, int64, error)
	SendWhatsApp(ctx context.Context, req CustomerWASendRequest) (CustomerWASendResult, error)
	ListLogs(ctx context.Context, limit int) ([]domain.CustomerWALog, error)
	SentPhones(ctx context.Context, templateName string) ([]domain.CustomerWASentPhone, error)
	ListTemplates(ctx context.Context) ([]whatsapp.Template, error)
}
