//go:build integration

package tablebooking

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type sentPush struct {
	owner, ownerType, title, body, route string
}

type fakeNotifier struct {
	mu   sync.Mutex
	sent []sentPush
	fail bool
}

func (f *fakeNotifier) Push(_ context.Context, id, typ, title, body string, data map[string]string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return false, errors.New("fcm down")
	}
	f.sent = append(f.sent, sentPush{id, typ, title, body, data["route"]})
	return true, nil
}

func (f *fakeNotifier) titles(typ string) []string {
	var out []string
	for _, p := range f.sent {
		if p.ownerType == typ {
			out = append(out, p.title)
		}
	}
	return out
}

func (e *env) drain(t *testing.T, n Notifier) {
	t.Helper()
	// Other tests leave their own outbox rows; mark everything older as done.
	if _, err := e.s.DispatchOutbox(context.Background(), n); err != nil {
		t.Fatal(err)
	}
}

func TestNotify_InstantBookingTellsBothSides(t *testing.T) {
	e := newEnv(t, 10, "instant")
	e.db.Exec(`UPDATE table_outbox_events SET published_at = NOW() WHERE published_at IS NULL`)
	if _, err := e.book(2, "cust-1", "k-notify-1"); err != nil {
		t.Fatal(err)
	}
	n := &fakeNotifier{}
	e.drain(t, n)
	if got := n.titles("seller"); len(got) != 1 || got[0] != "New table booking" {
		t.Fatalf("seller pushes = %v", got)
	}
	if got := n.titles("user"); len(got) != 1 || got[0] != "Table confirmed" {
		t.Fatalf("customer pushes = %v", got)
	}
	for _, p := range n.sent {
		if p.ownerType == "seller" && p.route != "/table-bookings?date=2026-12-17" {
			t.Fatalf("seller route = %q", p.route)
		}
		if p.ownerType == "user" && p.route != "" {
			t.Fatalf("customer got seller route %q", p.route)
		}
	}
	if !strings.Contains(n.sent[0].body, "2 guests") {
		t.Fatalf("body = %q", n.sent[0].body)
	}
	before := len(n.sent)
	e.drain(t, n)
	if len(n.sent) != before {
		t.Fatalf("same event delivered twice")
	}
}

func TestNotify_ManualFlowAndCancel(t *testing.T) {
	e := newEnv(t, 10, "manual")
	e.db.Exec(`UPDATE table_outbox_events SET published_at = NOW() WHERE published_at IS NULL`)
	b, err := e.book(3, "cust-2", "k-notify-2")
	if err != nil {
		t.Fatal(err)
	}
	n := &fakeNotifier{}
	e.drain(t, n)
	if got := n.titles("seller"); len(got) != 1 || got[0] != "New booking request" {
		t.Fatalf("seller = %v", got)
	}
	ctx := context.Background()
	if _, err := e.s.Transition(ctx, b.ID, StatusConfirmed, ActorSeller, "", "", "", e.shop); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Transition(ctx, b.ID, StatusCancelledSeller, ActorSeller, "", "full", "", e.shop); err != nil {
		t.Fatal(err)
	}
	e.drain(t, n)
	if got := n.titles("user"); len(got) != 2 || got[0] != "Table confirmed" || got[1] != "Booking cancelled" {
		t.Fatalf("customer = %v", got)
	}
}

func TestNotify_WalkInIsSilent(t *testing.T) {
	e := newEnv(t, 10, "instant")
	e.db.Exec(`UPDATE table_outbox_events SET published_at = NOW() WHERE published_at IS NULL`)
	_, _, err := e.s.Create(context.Background(), CreateInput{
		ShopID: e.shop, CustomerName: "Walk", SlotID: e.slot, PartySize: 2, Source: SourceWalkIn, ActorID: e.shop,
	})
	if err != nil {
		t.Fatal(err)
	}
	n := &fakeNotifier{}
	e.drain(t, n)
	if len(n.sent) != 0 {
		t.Fatalf("walk-in notified: %v", n.sent)
	}
}

func TestNotify_FailureRetriesThenStops(t *testing.T) {
	e := newEnv(t, 10, "instant")
	e.db.Exec(`UPDATE table_outbox_events SET published_at = NOW() WHERE published_at IS NULL`)
	b, err := e.book(2, "cust-3", "k-notify-3")
	if err != nil {
		t.Fatal(err)
	}
	bad := &fakeNotifier{fail: true}
	for i := 0; i < maxOutboxAttempts+2; i++ {
		e.drain(t, bad)
	}
	var open int
	e.db.Raw(`SELECT COUNT(*) FROM table_outbox_events WHERE aggregate_id = ? AND published_at IS NULL`, b.ID).Scan(&open)
	if open != 0 {
		t.Fatalf("failed event still open after %d attempts", maxOutboxAttempts)
	}
	good := &fakeNotifier{}
	e.drain(t, good)
	if len(good.sent) != 0 {
		t.Fatalf("given-up event was sent later")
	}
}

func TestNotify_ReminderOnce(t *testing.T) {
	e := newEnv(t, 10, "instant")
	if _, err := e.book(2, "cust-4", "k-notify-4"); err != nil {
		t.Fatal(err)
	}
	n := &fakeNotifier{}
	// Slot is 2026-12-17 20:00 IST = 14:30 UTC. Three hours out: too early.
	e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC) })
	if c, _ := e.s.SendReminders(context.Background(), n); c != 0 {
		t.Fatalf("reminded too early: %d", c)
	}
	e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 12, 45, 0, 0, time.UTC) })
	c, err := e.s.SendReminders(context.Background(), n)
	if err != nil || c < 1 {
		t.Fatalf("reminders = %d, %v", c, err)
	}
	again, _ := e.s.SendReminders(context.Background(), n)
	if again != 0 {
		t.Fatalf("reminded twice")
	}
}

func TestNotify_SummaryOncePerDayFromNineLocal(t *testing.T) {
	e := newEnv(t, 10, "instant")
	if _, err := e.book(4, "cust-5", "k-notify-5"); err != nil {
		t.Fatal(err)
	}
	n := &fakeNotifier{}
	// 07:30 IST on the day: too early.
	e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC) })
	e.s.SendDailySummaries(context.Background(), n)
	for _, p := range n.sent {
		if p.owner == e.shop {
			t.Fatalf("summary before 9:00")
		}
	}
	e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 4, 0, 0, 0, time.UTC) })
	e.s.SendDailySummaries(context.Background(), n)
	e.s.SendDailySummaries(context.Background(), n)
	count := 0
	for _, p := range n.sent {
		if p.owner == e.shop {
			count++
			if !strings.Contains(p.body, "1 booking today") || !strings.Contains(p.body, "4 guests") {
				t.Fatalf("summary body = %q", p.body)
			}
		}
	}
	if count != 1 {
		t.Fatalf("summaries for shop = %d, want 1", count)
	}
}
