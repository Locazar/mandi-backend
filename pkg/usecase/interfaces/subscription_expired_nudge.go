package interfaces

import (
	"context"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
)

// SubscriptionExpiredNudgeUseCase manages the daily automated reminder sent to
// sellers whose subscription has ALREADY expired (post-expiry nudge).
type SubscriptionExpiredNudgeUseCase interface {
	GetSettings(ctx context.Context) (domain.SubscriptionExpiredNudgeSettings, error)
	SaveSettings(ctx context.Context, settings domain.SubscriptionExpiredNudgeSettings) error

	GetTemplate(ctx context.Context) (domain.SubscriptionExpiredNudgeTemplate, error)
	SaveTemplate(ctx context.Context, tmpl domain.SubscriptionExpiredNudgeTemplate) error

	// RunSweep finds every seller with an expired subscription who hasn't been
	// nudged today, and sends them the template. Called once a day by the
	// in-process ticker and also triggerable on demand via the admin portal
	// "Run now" button. Idempotent: the sent ledger prevents double-sends.
	RunSweep(ctx context.Context) (SubscriptionExpiredNudgeSweepResult, error)

	// SendWhatsApp sends an approved WhatsApp template (Meta Cloud API) to the
	// selected sellers, or to a single test number. Synchronous; callers send
	// in small batches (max SubscriptionExpiredWAMaxBatch user IDs per call).
	SendWhatsApp(ctx context.Context, req SubscriptionExpiredWASendRequest) (SubscriptionExpiredWASendResult, error)

	// ListWhatsAppTemplates returns the APPROVED templates of the WhatsApp
	// Business Account, for the template picker in admin-portal.
	ListWhatsAppTemplates(ctx context.Context) ([]whatsapp.Template, error)

	// ListWhatsAppLog returns the most recent WhatsApp send attempts.
	ListWhatsAppLog(ctx context.Context, limit int) ([]domain.SubscriptionExpiredWALog, error)
}

// SubscriptionExpiredWAMaxBatch caps user IDs per SendWhatsApp call so one
// HTTP request stays well inside proxy/load-balancer timeouts.
const SubscriptionExpiredWAMaxBatch = 50

// SubscriptionExpiredWASendRequest describes one WhatsApp template send.
// Params fill the template body {{1}}, {{2}}, ... in order; each value may use
// the placeholders {{owner_name}}, {{shop_name}}, {{city}} and {{days_expired}}.
type SubscriptionExpiredWASendRequest struct {
	UserIDs      []string
	TestPhone    string
	TemplateName string
	Language     string
	HeaderImage  string
	Params       []string
	ResendToday  bool
	DryRun       bool
	SentBy       string
}

type SubscriptionExpiredWASendItem struct {
	UserID    string `json:"user_id"`
	ShopName  string `json:"shop_name"`
	Phone     string `json:"phone"`
	Status    string `json:"status"` // sent | failed | skipped | dry_run
	MessageID string `json:"message_id,omitempty"`
	Error     string `json:"error,omitempty"`
}

type SubscriptionExpiredWASendResult struct {
	Sent    int                             `json:"sent"`
	Failed  int                             `json:"failed"`
	Skipped int                             `json:"skipped"`
	Items   []SubscriptionExpiredWASendItem `json:"items"`
}

type SubscriptionExpiredNudgeSweepResult struct {
	Sent     int  `json:"sent"`
	Errors   int  `json:"errors"`
	Disabled bool `json:"disabled"`
}
