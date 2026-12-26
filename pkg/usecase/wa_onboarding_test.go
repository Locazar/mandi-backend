package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	repoi "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	uci "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/gorm"
)

const (
	obOwner = "919876543210"
	obTeam  = "919000000001"
)

// memRepo is an in-memory WAChatRepository.
type memRepo struct {
	repoi.WAChatRepository
	shopPhone string
	chats     []*domain.WAChat
	msgs      []domain.WAMessage
	claims    sync.Map
	mu        sync.Mutex // guards msgs
}

func (r *memRepo) ClaimInbound(_ context.Context, id string) (bool, error) {
	_, taken := r.claims.LoadOrStore(id, true)
	return !taken, nil
}

func (r *memRepo) find(ok func(*domain.WAChat) bool) (domain.WAChat, error) {
	var best *domain.WAChat
	for _, c := range r.chats {
		if ok(c) && (best == nil || latest(c.LastMessageAt, nil).After(latest(best.LastMessageAt, nil))) {
			best = c
		}
	}
	if best == nil {
		return domain.WAChat{}, gorm.ErrRecordNotFound
	}
	return *best, nil
}
func (r *memRepo) FindShopByPhone(_ context.Context, p string) (domain.ShopDetails, error) {
	if r.shopPhone != "" && p == r.shopPhone {
		return domain.ShopDetails{ID: "own-shop"}, nil
	}
	return domain.ShopDetails{}, gorm.ErrRecordNotFound
}
func (r *memRepo) FindActiveChat(_ context.Context, p, s string) (domain.WAChat, error) {
	return r.find(func(c *domain.WAChat) bool { return c.CustomerPhone == p && c.ShopID == s })
}
func (r *memRepo) FindActiveChatByCustomerPhone(_ context.Context, p string) (domain.WAChat, error) {
	return r.find(func(c *domain.WAChat) bool { return c.CustomerPhone == p })
}
func (r *memRepo) FindActiveChatBySellerPhone(_ context.Context, p string) (domain.WAChat, error) {
	return r.find(func(c *domain.WAChat) bool { return c.SellerPhone == p })
}
func (r *memRepo) FindChatByOutboundMsgID(_ context.Context, id string) (domain.WAChat, error) {
	for _, m := range r.msgs {
		if m.OutboundWaMsgID == id {
			return r.find(func(c *domain.WAChat) bool { return c.ID == m.ChatID })
		}
	}
	return domain.WAChat{}, gorm.ErrRecordNotFound
}
func (r *memRepo) CountRecentChatsForSeller(context.Context, string, time.Time) (int64, error) {
	return 1, nil
}
func (r *memRepo) CreateChat(_ context.Context, c domain.WAChat) error {
	r.chats = append(r.chats, &c)
	return nil
}
func (r *memRepo) SaveMessage(_ context.Context, m domain.WAMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, m)
	return nil
}
func (r *memRepo) HasInboundMessage(_ context.Context, id string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range r.msgs {
		if id != "" && m.WaMsgID == id {
			return true, nil
		}
	}
	return false, nil
}
func (r *memRepo) GetMessages(_ context.Context, id string) ([]domain.WAMessage, error) {
	var out []domain.WAMessage
	for _, m := range r.msgs {
		if m.ChatID == id {
			out = append(out, m)
		}
	}
	return out, nil
}
func (r *memRepo) UpdateLastMessage(_ context.Context, id, dir string) error {
	now := time.Now()
	for _, c := range r.chats {
		if c.ID == id {
			c.LastMessageAt = &now
			if dir == domain.WADirCustomerToSeller {
				c.LastCustomerMsgAt = &now
			} else {
				c.LastSellerMsgAt = &now
			}
		}
	}
	return nil
}

type sentMsg struct{ id, to, text string }

// fakeMeta records what would have been sent to WhatsApp.
type fakeMeta struct{ sent []sentMsg }

func (f *fakeMeta) RoundTrip(req *http.Request) (*http.Response, error) {
	var p struct {
		To   string `json:"to"`
		Text struct {
			Body string `json:"body"`
		} `json:"text"`
	}
	_ = json.NewDecoder(req.Body).Decode(&p)
	id := fmt.Sprintf("out%d", len(f.sent)+1)
	f.sent = append(f.sent, sentMsg{id, p.To, p.Text.Body})
	return &http.Response{StatusCode: 200, Header: http.Header{},
		Body: io.NopCloser(strings.NewReader(`{"messages":[{"id":"` + id + `"}]}`))}, nil
}

// noPush satisfies the notification dependency; pushes are not under test.
type noPush struct{ uci.NotificationUseCase }

func (noPush) SendPushNotification(context.Context, request.SendPushRequest) (bool, error) {
	return true, nil
}

func newBot(t *testing.T, repo *memRepo, team string) (func(from, body, quoted string) []sentMsg, *fakeMeta) {
	t.Helper()
	meta := &fakeMeta{}
	old := http.DefaultTransport
	http.DefaultTransport = meta
	t.Cleanup(func() { http.DefaultTransport = old })
	uc := &waChatUseCase{repo: repo, wa: whatsapp.NewClient("1", "t"), notification: noPush{},
		onboardingPhone: team, sellerAppURL: waDefaultSellerAppURL}
	n := 0
	return func(from, body, quoted string) []sentMsg {
		n++
		before := len(meta.sent)
		msg := domain.WAWHMessage{From: from, ID: fmt.Sprintf("in%d", n), Type: "text", Text: &domain.WAWHText{Body: body}}
		if quoted != "" {
			msg.Context = &domain.WAWHContext{ID: quoted}
		}
		_ = uc.routeMessage(context.Background(), msg, "Glam Salon")
		return meta.sent[before:]
	}, meta
}

func TestIsYes(t *testing.T) {
	for _, s := range []string{"YES", "yes", "Yes", " yes ", "Yes!", "yes.", "YES 👍", "yes ❤️", "haan ji", "Haan", "हाँ", "जी हां"} {
		if !isYes(s) {
			t.Errorf("isYes(%q) = false", s)
		}
	}
	for _, s := range []string{"", "no", "👍", "yes is it open today?", "yesterday", "not yes", "hi"} {
		if isYes(s) {
			t.Errorf("isYes(%q) = true", s)
		}
	}
}

func TestYesStartsOnboardingAndRelaysBothWays(t *testing.T) {
	repo := &memRepo{}
	send, _ := newBot(t, repo, obTeam)

	// The invitation template is unknown to the relay; the owner swipes on it.
	out := send(obOwner, "YES", "template-id")
	if len(out) != 2 || out[0].to != obOwner || !strings.Contains(out[0].text, waDefaultSellerAppURL) || out[1].to != obTeam {
		t.Fatalf("YES sent %+v", out)
	}
	if again := send(obOwner, "yes", ""); len(again) != 1 || again[0].to != obOwner {
		t.Fatalf("a repeated yes must not alert the team again: %+v", again)
	}

	out = send(obOwner, "Glam Salon, Raja Park", "")
	if len(out) != 2 || out[0].to != obTeam || !strings.Contains(out[0].text, "Raja Park") || out[1].text != waMsgOnboardingDetailsAck {
		t.Fatalf("details sent %+v", out)
	}
	alert := out[0].id
	if out = send(obOwner, "We open at 10", ""); len(out) != 1 || out[0].to != obTeam {
		t.Fatalf("later messages go to the team without another ack: %+v", out)
	}

	if out = send(obTeam, "I'll call you at 5", alert); len(out) != 1 || out[0].to != obOwner || !strings.Contains(out[0].text, "call you at 5") {
		t.Fatalf("team reply sent %+v", out)
	}
	if out = send(obTeam, "hello", ""); len(out) != 1 || out[0].text != waMsgOnboardingTeamSwipe {
		t.Fatalf("un-swiped team message sent %+v", out)
	}
}

func TestYesInsideLiveChatIsRelayed(t *testing.T) {
	now := time.Now()
	const shop = "911111111111"
	live := func(cust, sell string) *domain.WAChat {
		return &domain.WAChat{ID: "c1", ShopID: "shp_1", ShopName: "Shop", CustomerPhone: cust, SellerPhone: sell,
			LastCustomerMsgAt: &now, LastSellerMsgAt: &now, LastMessageAt: &now}
	}
	send, _ := newBot(t, &memRepo{chats: []*domain.WAChat{live(obOwner, shop)}}, obTeam)
	if out := send(obOwner, "yes", ""); len(out) == 0 || out[0].to != shop {
		t.Errorf("customer's yes went to %+v, want the shop", out)
	}
	send, _ = newBot(t, &memRepo{shopPhone: "9876543210", chats: []*domain.WAChat{live(shop, obOwner)}}, obTeam)
	if out := send(obOwner, "yes", ""); len(out) == 0 || out[0].to != shop {
		t.Errorf("seller's yes went to %+v, want the customer", out)
	}
}

func TestYesWithoutTeamPhoneAndExistingSeller(t *testing.T) {
	send, _ := newBot(t, &memRepo{}, "")
	if out := send(obOwner, "yes", ""); len(out) != 1 || out[0].to != obOwner {
		t.Errorf("no team phone: %+v", out)
	}
	if out := send(obOwner, "Glam Salon", ""); len(out) != 1 || out[0].text != waMsgOnboardingDetailsAck {
		t.Errorf("details, no team phone: %+v", out)
	}
	send, _ = newBot(t, &memRepo{shopPhone: "9876543210"}, obTeam)
	if out := send(obOwner, "yes", ""); len(out) == 0 || !strings.Contains(out[0].text, "already registered") {
		t.Errorf("existing seller: %+v", out)
	}
}

// Meta can deliver one message twice at the same moment.
func TestDuplicateDeliveryIsAnsweredOnce(t *testing.T) {
	_, meta := newBot(t, &memRepo{}, obTeam)
	uc := &waChatUseCase{repo: &memRepo{}, wa: whatsapp.NewClient("1", "t"), notification: noPush{},
		onboardingPhone: obTeam, sellerAppURL: waDefaultSellerAppURL}
	msg := domain.WAWHMessage{From: obOwner, ID: "wamid.same", Type: "text", Text: &domain.WAWHText{Body: "YES"}}
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = uc.routeMessage(context.Background(), msg, "Glam Salon")
		}()
	}
	wg.Wait()
	toOwner := 0
	for _, m := range meta.sent {
		if m.to == obOwner {
			toOwner++
		}
	}
	if toOwner != 1 {
		t.Errorf("owner got %d replies to one YES, want 1", toOwner)
	}
}

func TestOtherMessagesUnchanged(t *testing.T) {
	send, _ := newBot(t, &memRepo{}, obTeam)
	if out := send(obOwner, "hi", ""); len(out) != 1 || out[0].text != waMsgCustomerNoChat {
		t.Errorf("hi: %+v", out)
	}
}
