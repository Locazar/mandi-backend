package usecase

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	repoi "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

type callRequestUseCase struct {
	notification interfaces.NotificationUseCase
	adminRepo    repoi.AdminRepository
	wa           *whatsapp.Client

	// waTemplate is the approved WhatsApp template used to hand the request to
	// the seller on WhatsApp (WA_CALL_REQUEST_TEMPLATE). Empty = WhatsApp
	// delivery is off and only the push notification is sent. Body parameters,
	// in order: {{1}} shop name, {{2}} customer name, {{3}} customer phone,
	// {{4}} when (e.g. "as soon as possible").
	waTemplate     string
	waTemplateLang string

	waLimit callRequestLimiter
}

const (
	// callRequestRepeatWindow is how long a repeat request from the same
	// customer to the same shop is not sent to WhatsApp again.
	callRequestRepeatWindow = 10 * time.Minute
	// callRequestDailyMax caps WhatsApp messages one customer can cause in 24h.
	callRequestDailyMax = 10
)

// callRequestLimiter caps the paid WhatsApp messages one customer can trigger.
// In memory, so it is per server process and starts empty after a restart.
type callRequestLimiter struct {
	mu   sync.Mutex
	sent map[string][]callRequestSend // customer phone -> last 24h
}

type callRequestSend struct {
	shopID string
	at     time.Time
}

// allow records and permits a send, or returns why it is refused.
func (l *callRequestLimiter) allow(phone, shopID string, now time.Time) (bool, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent == nil {
		l.sent = make(map[string][]callRequestSend)
	}
	for p, sends := range l.sent {
		kept := sends[:0]
		for _, s := range sends {
			if now.Sub(s.at) < 24*time.Hour {
				kept = append(kept, s)
			}
		}
		if len(kept) == 0 {
			delete(l.sent, p)
		} else {
			l.sent[p] = kept
		}
	}
	for _, s := range l.sent[phone] {
		if s.shopID == shopID && now.Sub(s.at) < callRequestRepeatWindow {
			return false, "repeat request to the same shop"
		}
	}
	if len(l.sent[phone]) >= callRequestDailyMax {
		return false, "customer reached the daily limit"
	}
	l.sent[phone] = append(l.sent[phone], callRequestSend{shopID: shopID, at: now})
	return true, ""
}

func NewCallRequestUseCase(n interfaces.NotificationUseCase, adminRepo repoi.AdminRepository, wa *whatsapp.Client) interfaces.CallRequestUseCase {
	lang := waSetting("WA_CALL_REQUEST_TEMPLATE_LANG")
	if lang == "" {
		lang = "en"
	}
	return &callRequestUseCase{
		notification:   n,
		adminRepo:      adminRepo,
		wa:             wa,
		waTemplate:     waSetting("WA_CALL_REQUEST_TEMPLATE"),
		waTemplateLang: lang,
	}
}

// sendWhatsApp hands the request to the seller's WhatsApp number. Best effort:
// it runs in its own goroutine, never affects the push or the customer's
// response, and logs every failure. It is a no-op until a template is
// configured; once one is, anything that stops the message is logged.
func (uc *callRequestUseCase) sendWhatsApp(shopID, shopName, customerName, customerPhone, timeLabel string, phoneVerified bool) {
	if uc.waTemplate == "" {
		return
	}
	// A panic in a goroutine would take the whole server down.
	defer func() {
		if r := recover(); r != nil {
			log.Printf("ERROR [call_request] whatsapp to shop %s panicked: %v", shopID, r)
		}
	}()
	if !phoneVerified {
		log.Printf("WARN [call_request] whatsapp to shop %s skipped: customer phone not verified", shopID)
		return
	}
	if uc.wa == nil || uc.adminRepo == nil {
		log.Printf("WARN [call_request] whatsapp to shop %s skipped: %v", shopID, whatsapp.ErrNotConfigured)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	shop, err := uc.adminRepo.GetShopByID(ctx, shopID)
	if err != nil {
		log.Printf("WARN [call_request] whatsapp: shop %s lookup failed: %v", shopID, err)
		return
	}
	// Some shop phones are stored with a leading trunk 0 (09876543210).
	to := toE164IN(strings.TrimLeft(strings.TrimSpace(shop.Phone), "0"))
	if len(to) < 11 {
		log.Printf("WARN [call_request] whatsapp: shop %s not found or has no usable phone", shopID)
		return
	}
	// The shop's own name, not the one in the request, which the caller controls.
	if shop.ShopName != "" {
		shopName = shop.ShopName
	}
	if ok, why := uc.waLimit.allow(strip91(customerPhone), shopID, time.Now()); !ok {
		log.Printf("INFO [call_request] whatsapp to shop %s skipped: %s", shopID, why)
		return
	}
	// The template already prints +91 before the customer's number.
	if _, err := uc.wa.SendTemplate(to, uc.waTemplate, uc.waTemplateLang, shopName, customerName, strip91(customerPhone), timeLabel); err != nil {
		log.Printf("WARN [call_request] whatsapp to shop %s failed: %v", shopID, err)
	}
}

func (uc *callRequestUseCase) Submit(ctx context.Context, shopID, shopName, customerName, customerPhone, preferredTime string, phoneVerified bool) (bool, error) {
	timeLabel := map[string]string{
		"now":         "as soon as possible",
		"later_today": "later today",
		"tomorrow":    "tomorrow",
	}[preferredTime]
	if timeLabel == "" {
		timeLabel = "soon"
	}

	body := fmt.Sprintf("%s wants you to call them back · +91 %s · %s", customerName, customerPhone, timeLabel)
	if len(body) > 200 {
		body = body[:197] + "…"
	}

	pushReq := request.SendPushRequest{
		OwnerID:   shopID,
		OwnerType: "seller",
		Title:     "📞 Callback Request",
		Body:      body,
		EventType: "callback_request",
		Data: map[string]string{
			"type":           "callback_request",
			"shop_id":        shopID,
			"customer_name":  customerName,
			"customer_phone": customerPhone,
			"preferred_time": preferredTime,
		},
	}

	// Use Background context so the push completes even if the HTTP request is gone.
	delivered, err := uc.notification.SendPushNotification(context.Background(), pushReq)

	// WhatsApp copy for the seller, off the request path. Sent whatever the push
	// result was: a logged-out seller is exactly who needs it.
	go uc.sendWhatsApp(shopID, shopName, customerName, customerPhone, timeLabel, phoneVerified)

	return delivered, err
}
