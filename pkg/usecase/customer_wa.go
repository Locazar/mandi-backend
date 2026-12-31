package usecase

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repoInterfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	usecaseInterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

type customerWAUseCase struct {
	repo repoInterfaces.CustomerWARepository
	wa   *whatsapp.Client
}

func NewCustomerWAUseCase(repo repoInterfaces.CustomerWARepository, wa *whatsapp.Client) usecaseInterfaces.CustomerWAUseCase {
	return &customerWAUseCase{repo: repo, wa: wa}
}

func (uc *customerWAUseCase) ListCustomers(ctx context.Context, search string, limit, offset int) ([]domain.CustomerWACandidate, int64, error) {
	return uc.repo.ListCustomers(ctx, search, limit, offset)
}

func (uc *customerWAUseCase) ListLogs(ctx context.Context, limit int) ([]domain.CustomerWALog, error) {
	return uc.repo.ListLogs(ctx, limit)
}

func (uc *customerWAUseCase) SentPhones(ctx context.Context, templateName string) ([]domain.CustomerWASentPhone, error) {
	return uc.repo.SentPhones(ctx, strings.TrimSpace(templateName))
}

func (uc *customerWAUseCase) ListTemplates(ctx context.Context) ([]whatsapp.Template, error) {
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

var customerWATemplateNameRe = regexp.MustCompile(`^[a-z0-9_]{1,512}$`)

// customerNamedParamRe matches {{variable_name}} tokens (non-numeric).
var customerNamedParamRe = regexp.MustCompile(`^\{\{([a-z_][a-z0-9_]*)\}\}$`)

func customerParamName(raw string) string {
	if m := customerNamedParamRe.FindStringSubmatch(strings.TrimSpace(raw)); len(m) > 1 {
		return m[1]
	}
	return ""
}

// renderCustomerParams replaces {{owner_name}} / {{city}} tokens with
// customer-specific values.
func renderCustomerParams(params []string, c domain.CustomerWACandidate) []string {
	repl := strings.NewReplacer(
		"{{owner_name}}", customerFirstNonEmpty(c.FullName(), "Customer"),
		"{{city}}", "aapke sheher",
	)
	out := make([]string, 0, len(params))
	for _, p := range params {
		v := strings.TrimSpace(repl.Replace(p))
		if v == "" {
			v = "-"
		}
		out = append(out, v)
	}
	return out
}

func customerFirstNonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return strings.TrimSpace(v)
}

// normaliseCustomerPhone reuses the same E.164 logic as the seller WA sender.
func normaliseCustomerPhone(raw string) string {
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

const customerWASendGap = 120 * time.Millisecond

func (uc *customerWAUseCase) SendWhatsApp(ctx context.Context, req usecaseInterfaces.CustomerWASendRequest) (usecaseInterfaces.CustomerWASendResult, error) {
	result := usecaseInterfaces.CustomerWASendResult{Items: []usecaseInterfaces.CustomerWASendItem{}}

	req.TemplateName = strings.TrimSpace(req.TemplateName)
	req.Language = strings.TrimSpace(req.Language)
	if req.Language == "" {
		req.Language = "en"
	}
	if !customerWATemplateNameRe.MatchString(req.TemplateName) {
		return result, fmt.Errorf("template_name must be the approved template's name (lowercase letters, digits, underscore)")
	}
	if req.HeaderImage != "" && !strings.HasPrefix(req.HeaderImage, "https://") && !customerWAIsDigits(req.HeaderImage) {
		return result, fmt.Errorf("header_image must be a public https:// URL or a WhatsApp media ID")
	}
	if !req.DryRun && (uc.wa == nil || !uc.wa.Enabled()) {
		return result, whatsapp.ErrNotConfigured
	}

	// CSV broadcast: send directly to phone+name pairs, no DB lookup.
	if len(req.DirectPhones) > 0 {
		seen := map[string]bool{}
		for _, dp := range req.DirectPhones {
			phone := normaliseCustomerPhone(dp.Phone)
			base := usecaseInterfaces.CustomerWASendItem{UserID: "csv_" + dp.Phone, Name: dp.Name, Phone: phone, Status: "skipped"}
			switch {
			case phone == "":
				base.Error = "invalid phone number"
			case seen[phone]:
				base.Error = "duplicate phone in batch"
			default:
				seen[phone] = true
				if ctx.Err() != nil {
					base.Error = "request cancelled"
					break
				}
				c := domain.CustomerWACandidate{UserID: "csv_" + phone, FirstName: dp.Name, Phone: phone}
				item := uc.sendOne(ctx, req, c)
				uc.tally(&result, item)
				if !req.DryRun {
					time.Sleep(customerWASendGap)
				}
				continue
			}
			uc.tally(&result, base)
		}
		return result, nil
	}

	// Test send to a single number.
	if strings.TrimSpace(req.TestPhone) != "" {
		phone := normaliseCustomerPhone(req.TestPhone)
		if phone == "" {
			return result, fmt.Errorf("test_phone is not a valid mobile number")
		}
		sample := domain.CustomerWACandidate{UserID: "test", FirstName: "Test", LastName: "Customer", Phone: phone}
		if len(req.UserIDs) > 0 {
			if rs, _, err := uc.repo.ListCustomers(ctx, req.UserIDs[0], 1, 0); err == nil && len(rs) > 0 {
				for _, r := range rs {
					if r.UserID == req.UserIDs[0] {
						sample = r
						sample.Phone = phone
						break
					}
				}
			}
		}
		item := uc.sendOne(ctx, req, sample)
		uc.tally(&result, item)
		return result, nil
	}

	if len(req.UserIDs) == 0 {
		return result, fmt.Errorf("select at least one customer")
	}
	if len(req.UserIDs) > usecaseInterfaces.CustomerWAMaxBatch {
		return result, fmt.Errorf("send at most %d customers per request", usecaseInterfaces.CustomerWAMaxBatch)
	}

	// Fetch recipient data.
	// We fetch by scanning through the users table with an IN clause via the
	// existing ListCustomers; use an empty search and large limit to get all.
	// A dedicated FindByIDs query would be more efficient for large batches but
	// keeps dependencies minimal here.
	recipients, _, err := uc.repo.ListCustomers(ctx, "", 500, 0)
	if err != nil {
		return result, fmt.Errorf("load customers: %w", err)
	}
	byID := map[string]domain.CustomerWACandidate{}
	for _, r := range recipients {
		byID[r.UserID] = r
	}

	phones := make([]string, 0, len(req.UserIDs))
	selected := make([]domain.CustomerWACandidate, 0, len(req.UserIDs))
	for _, id := range req.UserIDs {
		c, ok := byID[id]
		if !ok {
			uc.tally(&result, usecaseInterfaces.CustomerWASendItem{UserID: id, Status: "skipped", Error: "customer not found"})
			continue
		}
		c.Phone = normaliseCustomerPhone(c.Phone)
		selected = append(selected, c)
		if c.Phone != "" {
			phones = append(phones, c.Phone)
		}
	}

	sentToday := map[string]bool{}
	if !req.ResendToday {
		if sentToday, err = uc.repo.PhonesSentToday(ctx, phones); err != nil {
			return result, fmt.Errorf("check today's sends: %w", err)
		}
	}

	seen := map[string]bool{}
	for _, c := range selected {
		base := usecaseInterfaces.CustomerWASendItem{UserID: c.UserID, Name: c.FullName(), Phone: c.Phone, Status: "skipped"}
		switch {
		case c.Phone == "":
			base.Error = "no valid phone number"
		case seen[c.Phone]:
			base.Error = "duplicate phone in this batch"
		case sentToday[c.Phone]:
			base.Error = "already sent today"
		default:
			seen[c.Phone] = true
			if ctx.Err() != nil {
				base.Error = "request cancelled"
				break
			}
			item := uc.sendOne(ctx, req, c)
			uc.tally(&result, item)
			if !req.DryRun {
				time.Sleep(customerWASendGap)
			}
			continue
		}
		uc.logSend(ctx, req, c, base)
		uc.tally(&result, base)
	}
	return result, nil
}

func (uc *customerWAUseCase) sendOne(ctx context.Context, req usecaseInterfaces.CustomerWASendRequest, c domain.CustomerWACandidate) usecaseInterfaces.CustomerWASendItem {
	item := usecaseInterfaces.CustomerWASendItem{UserID: c.UserID, Name: c.FullName(), Phone: c.Phone}
	rendered := renderCustomerParams(req.Params, c)
	bodyParams := make([]whatsapp.BodyParam, len(rendered))
	for i, v := range rendered {
		name := ""
		if i < len(req.Params) {
			name = customerParamName(req.Params[i])
		}
		bodyParams[i] = whatsapp.BodyParam{Name: name, Text: v}
	}
	if req.DryRun {
		item.Status = "dry_run"
		item.Error = "would send: " + strings.Join(rendered, " | ")
		return item
	}
	msgID, err := uc.wa.SendTemplateWithImageNamed(c.Phone, req.TemplateName, req.Language, req.HeaderImage, bodyParams)
	if err != nil {
		item.Status = "failed"
		item.Error = err.Error()
		log.Printf("WARN [CustomerWA]: send user=%s failed: %v", c.UserID, err)
	} else {
		item.Status = "sent"
		item.MsgID = msgID
	}
	uc.logSend(ctx, req, c, item)
	return item
}

func (uc *customerWAUseCase) logSend(ctx context.Context, req usecaseInterfaces.CustomerWASendRequest, c domain.CustomerWACandidate, item usecaseInterfaces.CustomerWASendItem) {
	if req.DryRun {
		return
	}
	errText := item.Error
	if len(errText) > 2000 {
		errText = errText[:2000]
	}
	entry := &domain.CustomerWALog{
		UserID:       item.UserID,
		Name:         c.FullName(),
		Phone:        item.Phone,
		TemplateName: req.TemplateName,
		Language:     req.Language,
		Status:       item.Status,
		MessageID:    item.MsgID,
		Error:        errText,
		SentBy:       req.SentBy,
	}
	if err := uc.repo.SaveLog(context.WithoutCancel(ctx), entry); err != nil {
		log.Printf("WARN [CustomerWA]: log write failed user=%s: %v", item.UserID, err)
	}
}

func (uc *customerWAUseCase) tally(res *usecaseInterfaces.CustomerWASendResult, item usecaseInterfaces.CustomerWASendItem) {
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

func customerWAIsDigits(s string) bool {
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
