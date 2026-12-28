package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repoi "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	"gorm.io/gorm"
)

// A real-shaped Meta status webhook for a message that failed because the
// seller is outside the 24h window.
func TestDecodeFailedStatus(t *testing.T) {
	raw := `{"object":"whatsapp_business_account","entry":[{"changes":[{"field":"messages","value":{
		"messaging_product":"whatsapp",
		"statuses":[{"id":"wamid.OUT1","status":"failed","timestamp":"1","recipient_id":"919999999999",
			"errors":[{"code":131047,"title":"Re-engagement message","message":"Re-engagement message",
			"error_data":{"details":"Message failed to send because more than 24 hours have passed"}}]}]}}]}]}`
	var p domain.WAWebhookPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	st := p.Entry[0].Changes[0].Value.Statuses
	if len(st) != 1 || st[0].ID != "wamid.OUT1" || st[0].Status != "failed" ||
		len(st[0].Errors) != 1 || st[0].Errors[0].Code != waErrOutsideWindow {
		t.Fatalf("decoded %+v", st)
	}
}

// statusRepo adds what the relay and handleStatus need on top of memRepo.
type statusRepo struct{ *memRepo }

func (r statusRepo) GetChatByID(_ context.Context, id string) (domain.WAChat, error) {
	return r.find(func(c *domain.WAChat) bool { return c.ID == id })
}
func (r statusRepo) FindMessageByOutboundID(_ context.Context, id string) (domain.WAMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range r.msgs {
		if m.OutboundWaMsgID == id {
			return m, nil
		}
	}
	return domain.WAMessage{}, gorm.ErrRecordNotFound
}
func (r statusRepo) SetOutboundID(_ context.Context, id, out string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.msgs {
		if r.msgs[i].ID == id {
			r.msgs[i].OutboundWaMsgID = out
		}
	}
	return nil
}

// slowMeta counts sends and holds each one open so concurrent handlers overlap.
type slowMeta struct{ n atomic.Int32 }

func (m *slowMeta) RoundTrip(*http.Request) (*http.Response, error) {
	id := m.n.Add(1)
	time.Sleep(50 * time.Millisecond)
	return &http.Response{StatusCode: 200, Header: http.Header{},
		Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"messages":[{"id":"tpl%d"}]}`, id)))}, nil
}

// Meta can deliver the same "failed" status twice at once; the seller must
// still get the template only once.
func TestDuplicateFailedStatusResendsOnce(t *testing.T) {
	meta := &slowMeta{}
	old := http.DefaultTransport
	http.DefaultTransport = meta
	t.Cleanup(func() { http.DefaultTransport = old })
	repo := statusRepo{&memRepo{
		chats: []*domain.WAChat{{ID: "chat-1", ShopID: "shp_a", ShopName: "Raju Furniture", SellerPhone: "919000000009"}},
		msgs:  []domain.WAMessage{{ID: "m1", ChatID: "chat-1", OutboundWaMsgID: "out1", Direction: domain.WADirCustomerToSeller, Body: "Hello"}},
	}}
	uc := &waChatUseCase{repo: repo, wa: whatsapp.NewClient("1", "t"), notification: noPush{}, sellerTemplate: "seller_enquiry", sellerTemplateLang: "en"}
	st := domain.WAWHStatus{ID: "out1", Status: "failed", Errors: []domain.WAWHError{{Code: waErrOutsideWindow}}}

	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); uc.handleStatus(context.Background(), st) }()
	}
	wg.Wait()
	if got := meta.n.Load(); got != 1 {
		t.Errorf("seller received %d templates, want 1", got)
	}
}

type oneShop struct{ repoi.AdminRepository }

func (oneShop) GetShopByID(context.Context, string) (domain.ShopDetails, error) {
	return domain.ShopDetails{ID: "shp_a", ShopName: "Raju Furniture", Phone: "9000000009"}, nil
}

func TestRepeatedWebsiteEnquiryIsRelayedOnce(t *testing.T) {
	repo := &memRepo{}
	_, meta := newBot(t, repo, "")
	uc := &waChatUseCase{repo: adminRepoOK{repo}, adminRepo: oneShop{}, wa: whatsapp.NewClient("1", "t"), notification: noPush{}}
	toSeller := func(id, body string) int {
		before := len(meta.sent)
		_ = uc.routeMessage(context.Background(), domain.WAWHMessage{From: "919111111111", ID: id, Type: "text", Text: &domain.WAWHText{Body: body}}, "Asha")
		n := 0
		for _, m := range meta.sent[before:] {
			if m.to == "919000000009" {
				n++
			}
		}
		return n
	}
	const enquiry = "Hello Raju Furniture!\n\nThank You\nBy Locazar · #A"
	if n := toSeller("in1", enquiry); n != 1 {
		t.Fatalf("first enquiry reached the seller %d times", n)
	}
	if n := toSeller("in2", enquiry); n != 0 {
		t.Errorf("the same enquiry sent again reached the seller %d times", n)
	}
	// Typed messages are never dropped, even when repeated.
	for i, body := range []string{"ok", "ok"} {
		if n := toSeller(fmt.Sprintf("typed%d", i), body); n != 1 {
			t.Errorf("typed message %d reached the seller %d times", i, n)
		}
	}
	// Later on, the same button is a new enquiry.
	for i := range repo.msgs {
		repo.msgs[i].CreatedAt = repo.msgs[i].CreatedAt.Add(-waRepeatEnquiryWindow)
	}
	if n := toSeller("in3", enquiry); n != 1 {
		t.Errorf("a later enquiry reached the seller %d times", n)
	}
}

type adminRepoOK struct{ *memRepo }

func (adminRepoOK) MarkAdminNotified(context.Context, string) error { return nil }
