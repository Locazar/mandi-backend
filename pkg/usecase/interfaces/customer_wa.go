package interfaces

import (
	"context"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
)

const CustomerWAMaxBatch = 50

// CustomerWASendRequest is the payload for a customer WhatsApp batch send.
type CustomerWASendRequest struct {
	UserIDs      []string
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
	ListTemplates(ctx context.Context) ([]whatsapp.Template, error)
}
