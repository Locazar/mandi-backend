package usecase

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// ── Minimal fakes: embed the interface, override only what notifications use.

type notifyFakeServices struct {
	repointerfaces.BookingServiceRepository
}

func (notifyFakeServices) GetService(_ context.Context, id string) (*domain.BookingService, error) {
	return &domain.BookingService{ID: id, ShopID: "shop_1", Name: "Threading", Active: true}, nil
}
func (notifyFakeServices) GetShopName(context.Context, string) (string, error) {
	return "Raju Salon", nil
}

type notifyFakeConfig struct {
	ucinterfaces.BookingConfigUseCase
}

func (notifyFakeConfig) Resolve(context.Context, ucinterfaces.ConfigScope) (svcbooking.ResolvedConfig, error) {
	return svcbooking.ResolvedConfig{"booking.timezone": "Asia/Kolkata"}, nil
}

type notifyFakeNotifier struct {
	ucinterfaces.NotificationUseCase
	sent chan request.SendPushRequest
}

func (n notifyFakeNotifier) SendPushNotification(_ context.Context, req request.SendPushRequest) (bool, error) {
	n.sent <- req
	return true, nil
}

func newNotifyTestUC() (*bookingUseCase, chan request.SendPushRequest) {
	sent := make(chan request.SendPushRequest, 8)
	return &bookingUseCase{
		services: notifyFakeServices{},
		config:   notifyFakeConfig{},
		notifier: notifyFakeNotifier{sent: sent},
	}, sent
}

// collect waits for exactly n pushes (they're sent from goroutines).
func collect(t *testing.T, sent chan request.SendPushRequest, n int) []request.SendPushRequest {
	t.Helper()
	var out []request.SendPushRequest
	for len(out) < n {
		select {
		case r := <-sent:
			out = append(out, r)
		case <-time.After(2 * time.Second):
			t.Fatalf("got %d pushes, want %d: %+v", len(out), n, out)
		}
	}
	select {
	case extra := <-sent:
		t.Fatalf("unexpected extra push: %+v", extra)
	case <-time.After(100 * time.Millisecond):
	}
	return out
}

func byOwner(reqs []request.SendPushRequest, ownerType string) *request.SendPushRequest {
	for i := range reqs {
		if reqs[i].OwnerType == ownerType {
			return &reqs[i]
		}
	}
	return nil
}

func testBooking(status domain.BookingStatus) *domain.Booking {
	start := time.Date(2026, 12, 16, 4, 30, 0, 0, time.UTC) // 10:00 AM IST
	cust := "user_1"
	return &domain.Booking{
		ID: "bk_1", Code: "ABC123", ShopID: "shop_1",
		ServiceIDs: []string{"svc_1"}, Mode: domain.BookingModeSlot,
		Status: status, CustomerName: "Sunita Rathore", CustomerID: &cust,
		StartAt: &start,
	}
}

func TestNotifyNewBooking_RequestGoesToSellerRequestsTab(t *testing.T) {
	uc, sent := newNotifyTestUC()
	uc.notifyNewBooking(testBooking(domain.BookingRequested))

	reqs := collect(t, sent, 1) // seller only — customer waits for the reply
	s := byOwner(reqs, "seller")
	if s == nil {
		t.Fatalf("no seller push: %+v", reqs)
	}
	if s.Title != "New booking request" {
		t.Errorf("title = %q", s.Title)
	}
	for _, want := range []string{"Sunita Rathore", "Threading", "Wed, 16 Dec, 10:00 AM", "confirm or decline"} {
		if !strings.Contains(s.Body, want) {
			t.Errorf("seller body %q missing %q", s.Body, want)
		}
	}
	if s.Data["tab"] != "requests" || s.Data["route"] != "/appointments" || s.Data["booking_code"] != "ABC123" {
		t.Errorf("seller data = %v", s.Data)
	}
}

func TestNotifyNewBooking_AutoConfirmTellsCustomerToo(t *testing.T) {
	uc, sent := newNotifyTestUC()
	uc.notifyNewBooking(testBooking(domain.BookingConfirmed))

	reqs := collect(t, sent, 2)
	s, c := byOwner(reqs, "seller"), byOwner(reqs, "user")
	if s == nil || c == nil {
		t.Fatalf("want seller + customer pushes: %+v", reqs)
	}
	if s.Title != "New booking confirmed" || s.Data["tab"] != "booked" {
		t.Errorf("seller push = %q tab=%q", s.Title, s.Data["tab"])
	}
	if c.Title != "Booking confirmed" {
		t.Errorf("customer title = %q", c.Title)
	}
	if !strings.Contains(c.Body, "Threading at Raju Salon on Wed, 16 Dec, 10:00 AM is confirmed") {
		t.Errorf("customer body = %q", c.Body)
	}
	if c.Data["link"] != "/b/ABC123" || c.OwnerID != "user_1" {
		t.Errorf("customer data = %v owner=%s", c.Data, c.OwnerID)
	}
}

func TestNotifyCustomerOutcome_DeclineIncludesReason(t *testing.T) {
	uc, sent := newNotifyTestUC()
	uc.notifyCustomerOutcome(testBooking(domain.BookingDeclined), "booking_cancelled", "Staff unavailable")

	c := collect(t, sent, 1)[0]
	if c.Title != "Booking declined" {
		t.Errorf("title = %q", c.Title)
	}
	if !strings.Contains(c.Body, "was declined by the shop. Reason: Staff unavailable") {
		t.Errorf("body = %q", c.Body)
	}
	if c.Data["booking_status"] != "DECLINED" {
		t.Errorf("status = %q", c.Data["booking_status"])
	}
}

func TestNotifyCustomerOutcome_NoCustomerNoPush(t *testing.T) {
	uc, sent := newNotifyTestUC()
	b := testBooking(domain.BookingConfirmed)
	b.CustomerID = nil // walk-in with no linked account
	uc.notifyCustomerOutcome(b, "booking_confirmed", "")
	collect(t, sent, 0)
}
