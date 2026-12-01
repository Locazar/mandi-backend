package usecase

import (
	"context"
	"fmt"
	"log"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	repoInterfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	usecaseInterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

type subscriptionExpiredNudgeUseCase struct {
	repo           repoInterfaces.SubscriptionExpiredNudgeRepository
	notificationUC usecaseInterfaces.NotificationUseCase
	wa             *whatsapp.Client
}

// NewSubscriptionExpiredNudgeUseCase wires the post-expiry nudge feature. wa
// may be nil (or unconfigured) — push nudges keep working and WhatsApp sends
// return whatsapp.ErrNotConfigured.
func NewSubscriptionExpiredNudgeUseCase(
	repo repoInterfaces.SubscriptionExpiredNudgeRepository,
	notificationUC usecaseInterfaces.NotificationUseCase,
	wa *whatsapp.Client,
) usecaseInterfaces.SubscriptionExpiredNudgeUseCase {
	return &subscriptionExpiredNudgeUseCase{repo: repo, notificationUC: notificationUC, wa: wa}
}

func (uc *subscriptionExpiredNudgeUseCase) GetSettings(ctx context.Context) (domain.SubscriptionExpiredNudgeSettings, error) {
	return uc.repo.GetSettings(ctx)
}

func (uc *subscriptionExpiredNudgeUseCase) SaveSettings(ctx context.Context, settings domain.SubscriptionExpiredNudgeSettings) error {
	return uc.repo.SaveSettings(ctx, settings)
}

func (uc *subscriptionExpiredNudgeUseCase) GetTemplate(ctx context.Context) (domain.SubscriptionExpiredNudgeTemplate, error) {
	return uc.repo.GetTemplate(ctx)
}

func (uc *subscriptionExpiredNudgeUseCase) SaveTemplate(ctx context.Context, tmpl domain.SubscriptionExpiredNudgeTemplate) error {
	if strings.TrimSpace(tmpl.Title) == "" || strings.TrimSpace(tmpl.Body) == "" {
		return fmt.Errorf("title and body are required")
	}
	return uc.repo.SaveTemplate(ctx, tmpl)
}

func (uc *subscriptionExpiredNudgeUseCase) RunSweep(ctx context.Context) (usecaseInterfaces.SubscriptionExpiredNudgeSweepResult, error) {
	settings, err := uc.repo.GetSettings(ctx)
	if err != nil {
		return usecaseInterfaces.SubscriptionExpiredNudgeSweepResult{}, fmt.Errorf("load settings: %w", err)
	}
	if !settings.Enabled {
		return usecaseInterfaces.SubscriptionExpiredNudgeSweepResult{Disabled: true}, nil
	}

	tmpl, err := uc.repo.GetTemplate(ctx)
	if err != nil {
		return usecaseInterfaces.SubscriptionExpiredNudgeSweepResult{}, fmt.Errorf("load template: %w", err)
	}
	if strings.TrimSpace(tmpl.Title) == "" || strings.TrimSpace(tmpl.Body) == "" {
		return usecaseInterfaces.SubscriptionExpiredNudgeSweepResult{}, nil
	}

	candidates, err := uc.repo.FindAlreadyExpired(ctx)
	if err != nil {
		return usecaseInterfaces.SubscriptionExpiredNudgeSweepResult{}, fmt.Errorf("find candidates: %w", err)
	}

	result := usecaseInterfaces.SubscriptionExpiredNudgeSweepResult{}
	for _, c := range candidates {
		// Round up: a subscription that expired 25 hours ago is "2 days expired".
		hoursExpired := time.Since(c.EndDate).Hours()
		daysExpired := int(math.Ceil(hoursExpired / 24))
		if daysExpired < 1 {
			daysExpired = 1
		}
		title := strings.ReplaceAll(tmpl.Title, "{{days_expired}}", strconv.Itoa(daysExpired))
		body := strings.ReplaceAll(tmpl.Body, "{{days_expired}}", strconv.Itoa(daysExpired))

		data := map[string]string{"event_type": "subscription_expired_nudge"}
		if tmpl.ImageURL != "" {
			data["image_url"] = tmpl.ImageURL
		}
		if tmpl.Route != "" {
			data["route"] = tmpl.Route
		}

		_, sendErr := uc.notificationUC.SendPushNotification(ctx, request.SendPushRequest{
			OwnerID:   c.UserID,
			OwnerType: "seller",
			Title:     title,
			Body:      body,
			Data:      data,
		})
		if sendErr != nil {
			log.Printf("WARN [SubscriptionExpiredNudge sweep]: send user=%s failed: %v", c.UserID, sendErr)
			result.Errors++
			continue
		}
		if markErr := uc.repo.MarkSent(ctx, c.UserID); markErr != nil {
			log.Printf("WARN [SubscriptionExpiredNudge sweep]: mark-sent failed user=%s: %v", c.UserID, markErr)
		}
		result.Sent++
	}
	return result, nil
}

// ── WhatsApp template sends ───────────────────────────────────────────────────

var waTemplateNameRe = regexp.MustCompile(`^[a-z0-9_]{1,512}$`)

// namedParamRe matches a param token that is exactly one named variable, e.g.
// "{{city}}" or "{{owner_name}}". These require parameter_name in the Cloud API.
var namedParamRe = regexp.MustCompile(`^\{\{([a-z_][a-z0-9_]*)\}\}$`)

// waParamName extracts the variable name from a {{variable_name}} token.
// Returns "" for positional tokens ({{1}}) or plain text values.
func waParamName(rawToken string) string {
	if m := namedParamRe.FindStringSubmatch(strings.TrimSpace(rawToken)); len(m) > 1 {
		return m[1]
	}
	return ""
}

// waSendGap spaces sends out (~8/s), well under Meta's per-number throughput.
const waSendGap = 120 * time.Millisecond

// normaliseWAPhone turns "98290 12345", "+91-98290-12345" or "09829012345"
// into "919829012345" (E.164 without '+'). Returns "" when it can't.
func normaliseWAPhone(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	d = strings.TrimPrefix(d, "00")
	if len(d) == 11 && strings.HasPrefix(d, "0") {
		d = d[1:]
	}
	if len(d) == 10 {
		d = "91" + d
	}
	if len(d) < 11 || len(d) > 15 {
		return ""
	}
	return d
}

func renderWAParams(params []string, r domain.SubscriptionExpiredWARecipient) []string {
	days := ""
	if r.EndDate != nil && r.EndDate.Before(time.Now()) {
		d := int(math.Ceil(time.Since(*r.EndDate).Hours() / 24))
		if d < 1 {
			d = 1
		}
		days = strconv.Itoa(d)
	}
	repl := strings.NewReplacer(
		"{{owner_name}}", waFirstNonEmpty(r.OwnerName, "Seller"),
		"{{shop_name}}", waFirstNonEmpty(r.ShopName, "aapki dukaan"),
		"{{city}}", waFirstNonEmpty(r.City, "aapke sheher"),
		"{{days_expired}}", waFirstNonEmpty(days, "kuch"),
	)
	out := make([]string, 0, len(params))
	for _, p := range params {
		out = append(out, strings.TrimSpace(repl.Replace(p)))
	}
	return out
}

func waFirstNonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return strings.TrimSpace(v)
}

func (uc *subscriptionExpiredNudgeUseCase) SendWhatsApp(ctx context.Context, req usecaseInterfaces.SubscriptionExpiredWASendRequest) (usecaseInterfaces.SubscriptionExpiredWASendResult, error) {
	result := usecaseInterfaces.SubscriptionExpiredWASendResult{Items: []usecaseInterfaces.SubscriptionExpiredWASendItem{}}

	req.TemplateName = strings.TrimSpace(req.TemplateName)
	req.Language = strings.TrimSpace(req.Language)
	if req.Language == "" {
		req.Language = "en"
	}
	if !waTemplateNameRe.MatchString(req.TemplateName) {
		return result, fmt.Errorf("template_name must be the approved template's name (lowercase letters, digits, underscore)")
	}
	if req.HeaderImage != "" && !strings.HasPrefix(req.HeaderImage, "https://") && !waIsDigits(req.HeaderImage) {
		return result, fmt.Errorf("header_image must be a public https:// URL or a WhatsApp media ID")
	}
	if !req.DryRun && (uc.wa == nil || !uc.wa.Enabled()) {
		return result, whatsapp.ErrNotConfigured
	}

	// Test send to one number (the admin's own phone) before a real batch.
	if strings.TrimSpace(req.TestPhone) != "" {
		phone := normaliseWAPhone(req.TestPhone)
		if phone == "" {
			return result, fmt.Errorf("test_phone is not a valid mobile number")
		}
		sample := domain.SubscriptionExpiredWARecipient{UserID: "test", ShopName: "Test Shop", OwnerName: "Test", City: "Jaipur", Phone: phone}
		if len(req.UserIDs) > 0 {
			if rs, err := uc.repo.FindWARecipients(ctx, req.UserIDs[:1]); err == nil && len(rs) > 0 {
				sample = rs[0]
				sample.Phone = phone
			}
		}
		item := uc.sendOneWA(ctx, req, sample)
		uc.tally(&result, item)
		return result, nil
	}

	if len(req.UserIDs) == 0 {
		return result, fmt.Errorf("select at least one seller")
	}
	if len(req.UserIDs) > usecaseInterfaces.SubscriptionExpiredWAMaxBatch {
		return result, fmt.Errorf("send at most %d sellers per request", usecaseInterfaces.SubscriptionExpiredWAMaxBatch)
	}

	recipients, err := uc.repo.FindWARecipients(ctx, req.UserIDs)
	if err != nil {
		return result, fmt.Errorf("load sellers: %w", err)
	}
	found := map[string]bool{}
	phones := make([]string, 0, len(recipients))
	for i := range recipients {
		found[recipients[i].UserID] = true
		recipients[i].Phone = normaliseWAPhone(recipients[i].Phone)
		if recipients[i].Phone != "" {
			phones = append(phones, recipients[i].Phone)
		}
	}
	for _, id := range req.UserIDs {
		if !found[id] {
			uc.tally(&result, usecaseInterfaces.SubscriptionExpiredWASendItem{UserID: id, Status: "skipped", Error: "shop not found"})
		}
	}

	sentToday := map[string]bool{}
	if !req.ResendToday {
		if sentToday, err = uc.repo.PhonesSentToday(ctx, phones); err != nil {
			return result, fmt.Errorf("check today's sends: %w", err)
		}
	}

	seen := map[string]bool{}
	for _, r := range recipients {
		base := usecaseInterfaces.SubscriptionExpiredWASendItem{UserID: r.UserID, ShopName: r.ShopName, Phone: r.Phone, Status: "skipped"}
		switch {
		case r.Phone == "":
			base.Error = "no valid phone number"
		case seen[r.Phone]:
			base.Error = "duplicate phone in this batch"
		case sentToday[r.Phone]:
			base.Error = "already sent today"
		default:
			seen[r.Phone] = true
			if ctx.Err() != nil {
				base.Error = "request cancelled"
				break
			}
			item := uc.sendOneWA(ctx, req, r)
			uc.tally(&result, item)
			if !req.DryRun {
				time.Sleep(waSendGap)
			}
			continue
		}
		uc.logWA(ctx, req, r, base)
		uc.tally(&result, base)
	}
	return result, nil
}

func (uc *subscriptionExpiredNudgeUseCase) sendOneWA(ctx context.Context, req usecaseInterfaces.SubscriptionExpiredWASendRequest, r domain.SubscriptionExpiredWARecipient) usecaseInterfaces.SubscriptionExpiredWASendItem {
	item := usecaseInterfaces.SubscriptionExpiredWASendItem{UserID: r.UserID, ShopName: r.ShopName, Phone: r.Phone}
	rendered := renderWAParams(req.Params, r)
	// Build BodyParams, attaching the variable name when the raw token is a
	// named-variable reference ({{city}} → name "city"). Meta's Cloud API v19+
	// requires parameter_name for templates created with named variables.
	bodyParams := make([]whatsapp.BodyParam, len(rendered))
	for i, v := range rendered {
		name := ""
		if i < len(req.Params) {
			name = waParamName(req.Params[i])
		}
		bodyParams[i] = whatsapp.BodyParam{Name: name, Text: v}
	}
	if req.DryRun {
		item.Status = "dry_run"
		item.Error = "would send: " + strings.Join(rendered, " | ")
		return item
	}
	msgID, err := uc.wa.SendTemplateWithImageNamed(r.Phone, req.TemplateName, req.Language, req.HeaderImage, bodyParams)
	if err != nil {
		item.Status = "failed"
		item.Error = err.Error()
		log.Printf("WARN [SubscriptionExpiredWA]: send user=%s failed: %v", r.UserID, err)
	} else {
		item.Status = "sent"
		item.MessageID = msgID
	}
	uc.logWA(ctx, req, r, item)
	return item
}

func (uc *subscriptionExpiredNudgeUseCase) logWA(ctx context.Context, req usecaseInterfaces.SubscriptionExpiredWASendRequest, r domain.SubscriptionExpiredWARecipient, item usecaseInterfaces.SubscriptionExpiredWASendItem) {
	if req.DryRun {
		return
	}
	errText := item.Error
	if len(errText) > 2000 {
		errText = errText[:2000]
	}
	entry := &domain.SubscriptionExpiredWALog{
		UserID:       item.UserID,
		ShopName:     r.ShopName,
		Phone:        item.Phone,
		TemplateName: req.TemplateName,
		Language:     req.Language,
		Status:       item.Status,
		MessageID:    item.MessageID,
		Error:        errText,
		SentBy:       req.SentBy,
	}
	if err := uc.repo.SaveWALog(context.WithoutCancel(ctx), entry); err != nil {
		log.Printf("WARN [SubscriptionExpiredWA]: log write failed user=%s: %v", item.UserID, err)
	}
}

func (uc *subscriptionExpiredNudgeUseCase) tally(res *usecaseInterfaces.SubscriptionExpiredWASendResult, item usecaseInterfaces.SubscriptionExpiredWASendItem) {
	switch item.Status {
	case "sent":
		res.Sent++
	case "failed":
		res.Failed++
	default:
		res.Skipped++
	}
	res.Items = append(res.Items, item)
}

func (uc *subscriptionExpiredNudgeUseCase) ListWhatsAppLog(ctx context.Context, limit int) ([]domain.SubscriptionExpiredWALog, error) {
	return uc.repo.ListWALogs(ctx, limit)
}

func waIsDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (uc *subscriptionExpiredNudgeUseCase) ListWhatsAppTemplates(ctx context.Context) ([]whatsapp.Template, error) {
	if uc.wa == nil {
		return nil, whatsapp.ErrNotConfigured
	}
	all, err := uc.wa.ListTemplates()
	if err != nil {
		return nil, err
	}
	approved := make([]whatsapp.Template, 0, len(all))
	for _, t := range all {
		if strings.EqualFold(t.Status, "APPROVED") {
			approved = append(approved, t)
		}
	}
	return approved, nil
}
