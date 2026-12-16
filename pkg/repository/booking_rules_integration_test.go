//go:build integration

package repository

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"gorm.io/gorm"
)

// setupRulesDB resets the booking schema (all migrations) and seeds a shop
// with three providers and two chairs.
func setupRulesDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupBookingDB(t)
	must(t, db, `INSERT INTO shop_details (id) VALUES ('shop_1') ON CONFLICT DO NOTHING`)
	must(t, db, `INSERT INTO booking_resources (id, shop_id, type, name) VALUES
		('r1','shop_1','STAFF','A'),('r2','shop_1','STAFF','B'),('r3','shop_1','STAFF','C'),
		('c1','shop_1','CHAIR','C1'),('c2','shop_1','CHAIR','C2')`)
	return db
}

func newBooking(code, provider, chair, status string, start time.Time) *domain.Booking {
	end := start.Add(30 * time.Minute)
	b := &domain.Booking{
		Code: code, ShopID: "shop_1", ServiceIDs: []string{}, ResourceID: &provider, Mode: domain.BookingModeSlot,
		Source: domain.BookingSourceApp, Status: domain.BookingStatus(status), StartAt: &start, EndAt: &end,
		CustomerPhone: "+911", PriceDisplayCurrency: "INR",
	}
	if chair != "" {
		b.EquipmentID = &chair
	}
	return b
}

// Three providers share two chairs: of three simultaneous bookings exactly
// two succeed, and the third is refused by the database itself.
func TestIntegration_Rules_ThreeProvidersTwoChairs(t *testing.T) {
	db := setupRulesDB(t)
	repo := NewBookingRepository(db)
	start := time.Date(2030, 6, 4, 10, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	results := make([]error, 3)
	for i, p := range []string{"r1", "r2", "r3"} {
		wg.Add(1)
		go func(i int, p string) {
			defer wg.Done()
			// Everyone tries chair c1 then c2, as the use case does.
			var err error
			for _, chair := range []string{"c1", "c2"} {
				err = repo.CreateBooking(context.Background(), newBooking("code"+p+chair, p, chair, "CONFIRMED", start))
				var overlap repointerfaces.ErrBookingOverlap
				if err == nil || !errors.As(err, &overlap) {
					break
				}
			}
			results[i] = err
		}(i, p)
	}
	wg.Wait()
	ok, refused := 0, 0
	for _, err := range results {
		var overlap repointerfaces.ErrBookingOverlap
		switch {
		case err == nil:
			ok++
		case errors.As(err, &overlap):
			refused++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 2 || refused != 1 {
		t.Fatalf("ok=%d refused=%d, want 2 and 1", ok, refused)
	}
}

func TestIntegration_Rules_ProviderCannotBeDoubleBookedButOthersCan(t *testing.T) {
	db := setupRulesDB(t)
	repo := NewBookingRepository(db)
	start := time.Date(2030, 6, 4, 10, 0, 0, 0, time.UTC)
	if err := repo.CreateBooking(context.Background(), newBooking("a1", "r1", "", "CONFIRMED", start)); err != nil {
		t.Fatal(err)
	}
	var overlap repointerfaces.ErrBookingOverlap
	if err := repo.CreateBooking(context.Background(), newBooking("a2", "r1", "", "CONFIRMED", start.Add(15*time.Minute))); !errors.As(err, &overlap) {
		t.Errorf("same provider overlapping: err = %v", err)
	}
	if err := repo.CreateBooking(context.Background(), newBooking("a3", "r2", "", "CONFIRMED", start.Add(15*time.Minute))); err != nil {
		t.Errorf("other provider at the same time must be allowed: %v", err)
	}
}

func TestIntegration_Rules_CancelledAndNewStatusesFreeTheSlot(t *testing.T) {
	db := setupRulesDB(t)
	repo := NewBookingRepository(db)
	start := time.Date(2030, 6, 4, 10, 0, 0, 0, time.UTC)
	for i, st := range []string{"EXPIRED", "CANCELLED_LATE", "INCOMPLETE", "WAITING"} {
		code := "s" + st
		if err := repo.CreateBooking(context.Background(), newBooking(code, "r1", "c1", st, start)); err != nil {
			t.Fatalf("%s should be storable: %v", st, err)
		}
		_ = i
	}
}

func TestIntegration_Rules_IdempotencyKeyIsUniquePerShop(t *testing.T) {
	db := setupRulesDB(t)
	repo := NewBookingRepository(db)
	start := time.Date(2030, 6, 4, 10, 0, 0, 0, time.UTC)
	key := "abc"
	a := newBooking("k1", "r1", "", "CONFIRMED", start)
	a.IdempotencyKey = &key
	if err := repo.CreateBooking(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	b := newBooking("k2", "r2", "", "CONFIRMED", start)
	b.IdempotencyKey = &key
	var dup repointerfaces.ErrBookingDuplicate
	if err := repo.CreateBooking(context.Background(), b); !errors.As(err, &dup) {
		t.Fatalf("err = %v, want duplicate", err)
	}
	got, err := repo.GetBookingByIdempotencyKey(context.Background(), "shop_1", key)
	if err != nil || got.ID != a.ID {
		t.Fatalf("lookup = %v, %v", got, err)
	}
	if _, err := repo.GetBookingByIdempotencyKey(context.Background(), "shop_1", "nope"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("missing key err = %v", err)
	}
}

func TestIntegration_Rules_StatusUpdateIsVersionChecked(t *testing.T) {
	db := setupRulesDB(t)
	repo := NewBookingRepository(db)
	ctx := context.Background()
	start := time.Date(2030, 6, 4, 10, 0, 0, 0, time.UTC)
	b := newBooking("v1", "r1", "", "CONFIRMED", start)
	if err := repo.CreateBooking(ctx, b); err != nil {
		t.Fatal(err)
	}
	first, _ := repo.GetBookingByID(ctx, b.ID)
	second, _ := repo.GetBookingByID(ctx, b.ID) // two staff open the same booking

	first.Status = domain.BookingCheckedIn
	if err := repo.UpdateBookingStatus(ctx, first, &domain.BookingEvent{BookingID: b.ID, Type: "CHECKED_IN", Actor: domain.ActorSeller}); err != nil {
		t.Fatal(err)
	}
	if first.Version != 1 {
		t.Errorf("version after update = %d, want 1", first.Version)
	}
	second.Status = domain.BookingNoShow
	var stale repointerfaces.ErrBookingStale
	if err := repo.UpdateBookingStatus(ctx, second, &domain.BookingEvent{BookingID: b.ID, Type: "NO_SHOW", Actor: domain.ActorSeller}); !errors.As(err, &stale) {
		t.Fatalf("stale write err = %v, want ErrBookingStale", err)
	}
	now, _ := repo.GetBookingByID(ctx, b.ID)
	if now.Status != domain.BookingCheckedIn || now.Version != 1 {
		t.Errorf("stored = %s v%d; the stale write must not land", now.Status, now.Version)
	}
	var events int64
	db.Model(&domain.BookingEvent{}).Where("booking_id = ?", b.ID).Count(&events)
	if events != 1 {
		t.Errorf("events = %d, want 1 (the rejected write logs nothing)", events)
	}
}

func TestIntegration_Rules_CustomerQueries(t *testing.T) {
	db := setupRulesDB(t)
	repo := NewBookingRepository(db)
	ctx := context.Background()
	start := time.Date(2030, 6, 4, 10, 0, 0, 0, time.UTC)

	// Two no-shows by phone (a guest), one very old, one completed.
	for i, st := range []string{"NO_SHOW", "NO_SHOW", "NO_SHOW", "COMPLETED"} {
		s := start.AddDate(0, 0, -10*(i+1))
		if i == 2 {
			s = start.AddDate(-1, 0, 0) // a year ago: outside the 6-month window
		}
		b := newBooking("n"+st+string(rune('a'+i)), "r1", "", st, s)
		if err := repo.CreateBooking(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	n, err := repo.CountCustomerNoShows(ctx, "", "+911", start.AddDate(0, 0, -180))
	if err != nil || n != 2 {
		t.Errorf("no-shows in window = %d, %v; want 2", n, err)
	}
	if n, _ := repo.CountCustomerNoShows(ctx, "", "", start.AddDate(0, 0, -180)); n != 0 {
		t.Errorf("an unidentifiable customer has no history, got %d", n)
	}

	// Active bookings that day, and the overlap lookup, across shops.
	must(t, db, `INSERT INTO shop_details (id) VALUES ('shop_2')`)
	must(t, db, `INSERT INTO booking_resources (id, shop_id, type, name) VALUES ('x1','shop_2','STAFF','X')`)
	if err := repo.CreateBooking(ctx, newBooking("act1", "r2", "", "CONFIRMED", start)); err != nil {
		t.Fatal(err)
	}
	other := newBooking("act2", "x1", "", "REQUESTED", start.Add(60*time.Minute))
	other.ShopID = "shop_2"
	if err := repo.CreateBooking(ctx, other); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2030, 6, 4, 0, 0, 0, 0, time.UTC)
	if c, _ := repo.CountCustomerActiveInRange(ctx, "shop_1", "", "+911", day, day.AddDate(0, 0, 1)); c != 1 {
		t.Errorf("active at shop_1 that day = %d, want 1 (shop_2's booking must not count)", c)
	}
	clash, err := repo.ListCustomerOverlapping(ctx, "", "+911", start.Add(15*time.Minute), start.Add(75*time.Minute))
	if err != nil || len(clash) != 2 {
		t.Errorf("overlaps across shops = %d, %v; want 2", len(clash), err)
	}

	// Blocked list matches by phone or by account.
	must(t, db, `INSERT INTO booking_blocked_customers (id, shop_id, phone) VALUES ('bcus_1','shop_1','+912')`)
	if ok, _ := repo.IsCustomerBlocked(ctx, "shop_1", "", "+912"); !ok {
		t.Error("blocked phone not detected")
	}
	if ok, _ := repo.IsCustomerBlocked(ctx, "shop_2", "", "+912"); ok {
		t.Error("a block at one shop must not apply at another")
	}
	if ok, _ := repo.IsCustomerBlocked(ctx, "shop_1", "", "+913"); ok {
		t.Error("someone else is not blocked")
	}

	// Per-provider load for "Any available".
	load, err := repo.CountActiveByResourceInRange(ctx, []string{"r1", "r2"}, day, day.AddDate(0, 0, 1))
	if err != nil || load["r2"] != 1 || load["r1"] != 0 {
		t.Errorf("load = %v, %v", load, err)
	}
}

// Moving a booking into a provider's or chair's taken time is refused by the
// database, reported as an overlap, and leaves the booking untouched.
func TestIntegration_Rules_RescheduleIntoTakenSlotRefused(t *testing.T) {
	db := setupRulesDB(t)
	repo := NewBookingRepository(db)
	ctx := context.Background()
	ten := time.Date(2030, 6, 4, 10, 0, 0, 0, time.UTC)
	a := newBooking("m1", "r1", "c1", "CONFIRMED", ten)
	b := newBooking("m2", "r1", "c2", "CONFIRMED", ten.Add(2*time.Hour))
	c := newBooking("m3", "r2", "c1", "CONFIRMED", ten.Add(4*time.Hour))
	for _, x := range []*domain.Booking{a, b, c} {
		if err := repo.CreateBooking(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	var overlap repointerfaces.ErrBookingOverlap

	// Same provider, taken time.
	mv, _ := repo.GetBookingByID(ctx, a.ID)
	start, end := ten.Add(2*time.Hour), ten.Add(150*time.Minute)
	mv.StartAt, mv.EndAt = &start, &end
	if err := repo.UpdateBookingStatus(ctx, mv, nil); !errors.As(err, &overlap) {
		t.Fatalf("provider clash err = %v", err)
	}
	if mv.Version != 0 {
		t.Errorf("version after refused write = %d, want 0", mv.Version)
	}
	// Different provider, but its chair is taken then.
	mv, _ = repo.GetBookingByID(ctx, b.ID)
	s2, e2 := ten.Add(4*time.Hour), ten.Add(270*time.Minute)
	r2, ch := "r3", "c1"
	mv.StartAt, mv.EndAt, mv.ResourceID, mv.EquipmentID = &s2, &e2, &r2, &ch
	if err := repo.UpdateBookingStatus(ctx, mv, nil); !errors.As(err, &overlap) {
		t.Fatalf("chair clash err = %v", err)
	}
	// A free time works, and the row really moved.
	mv, _ = repo.GetBookingByID(ctx, b.ID)
	s3, e3 := ten.Add(6*time.Hour), ten.Add(390*time.Minute)
	mv.StartAt, mv.EndAt, mv.RescheduleCount = &s3, &e3, 1
	if err := repo.UpdateBookingStatus(ctx, mv, &domain.BookingEvent{BookingID: b.ID, Type: "RESCHEDULED", Actor: domain.ActorCustomer}); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.GetBookingByID(ctx, b.ID)
	if !got.StartAt.Equal(s3) || got.RescheduleCount != 1 || got.Version != 1 {
		t.Errorf("stored start %v count %d version %d", got.StartAt, got.RescheduleCount, got.Version)
	}
}

func TestIntegration_Rules_ExpirySweepQueries(t *testing.T) {
	db := setupRulesDB(t)
	repo := NewBookingRepository(db)
	ctx := context.Background()
	now := time.Date(2030, 6, 3, 10, 0, 0, 0, time.UTC)
	slot := now.AddDate(0, 0, 1)
	past, future := now.Add(-time.Minute), now.Add(time.Minute)

	mk := func(code, prov string, status string, off time.Duration, exp *time.Time) *domain.Booking {
		b := newBooking(code, prov, "", status, slot.Add(off))
		b.ExpiresAt = exp
		if err := repo.CreateBooking(ctx, b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	lapsed := mk("e1", "r1", "REQUESTED", 0, &past)
	mk("e2", "r1", "REQUESTED", time.Hour, &future) // not due yet
	mk("e3", "r1", "REQUESTED", 2*time.Hour, nil)   // no deadline (older request)
	mk("e4", "r2", "CONFIRMED", 0, &past)           // answered: must not be listed
	got, err := repo.ListExpiredRequests(ctx, now, 10)
	if err != nil || len(got) != 1 || got[0].ID != lapsed.ID {
		t.Fatalf("expired = %v, %v; want only %s", got, err, lapsed.ID)
	}
	if got, _ := repo.ListExpiredRequests(ctx, now, 0); len(got) != 0 {
		t.Errorf("a limit of 0 returns %d rows", len(got))
	}

	// Proposals.
	p := mk("p1", "r3", "CONFIRMED", 0, nil)
	p.ProposedStartAt, p.ProposalExpiresAt = &slot, &past
	if err := db.Exec(`UPDATE bookings SET proposed_start_at = ?, proposal_expires_at = ? WHERE id = ?`, slot, past, p.ID).Error; err != nil {
		t.Fatal(err)
	}
	lp, err := repo.ListLapsedProposals(ctx, now, 10)
	if err != nil || len(lp) != 1 || lp[0].ID != p.ID {
		t.Fatalf("lapsed proposals = %v, %v", lp, err)
	}

	// Outcomes: one lapsed (still REQUESTED here), one answered.
	out, err := repo.ShopRequestOutcomes(ctx, "shop_1", time.Now().AddDate(0, 0, -1))
	if err != nil || out.Waiting != 2 || out.Answered != 1 {
		t.Errorf("outcomes = %+v, %v", out, err)
	}
	// Late cancellations are counted by phone.
	mk("l1", "r1", "CANCELLED_LATE", 3*time.Hour, nil)
	if n, _ := repo.CountCustomerLateCancels(ctx, "", "+911", now.AddDate(0, 0, -180)); n != 1 {
		t.Errorf("late cancels = %d, want 1", n)
	}
}

// The arrival sweep sees only open bookings that should have started, inside
// its look-back window, and a no-show re-taking its slot is refused when the
// slot was given away.
func TestIntegration_Rules_ArrivalSweepQueryAndUndoNoShow(t *testing.T) {
	db := setupRulesDB(t)
	repo := NewBookingRepository(db)
	ctx := context.Background()
	now := time.Date(2030, 6, 4, 12, 0, 0, 0, time.UTC)
	since := now.Add(-48 * time.Hour)

	mk := func(code, prov, status string, start time.Time) *domain.Booking {
		b := newBooking(code, prov, "", status, start)
		if err := repo.CreateBooking(ctx, b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	due := mk("o1", "r1", "CONFIRMED", now.Add(-30*time.Minute))
	mk("o2", "r2", "CHECKED_IN", now.Add(-20*time.Minute))
	mk("o3", "r3", "IN_SERVICE", now.Add(-10*time.Minute))
	mk("o4", "r1", "CONFIRMED", now.Add(time.Hour))     // not started yet
	mk("o5", "r2", "CONFIRMED", now.Add(-72*time.Hour)) // older than the look-back
	mk("o6", "r3", "COMPLETED", now.Add(-5*time.Hour))  // finished
	mk("o7", "r2", "NO_SHOW", now.Add(-3*time.Hour))    // already marked
	got, err := repo.ListOpenPastStart(ctx, now, since, 10)
	if err != nil || len(got) != 3 {
		t.Fatalf("got %d rows, %v; want the 3 open ones that should have started", len(got), err)
	}
	if got[0].ID != due.ID {
		t.Errorf("oldest first: got %s first", got[0].ID)
	}
	if lim, _ := repo.ListOpenPastStart(ctx, now, since, 2); len(lim) != 2 {
		t.Errorf("limit not applied: %d", len(lim))
	}

	// New columns round-trip through the versioned update.
	mins, at := 20, now
	due.RunningLateMin, due.RunningLateAt = &mins, &at
	due.NoShowAt = &at
	cur, _ := repo.GetBookingByID(ctx, due.ID)
	cur.RunningLateMin, cur.RunningLateAt, cur.NoShowAt, cur.ArrivalPromptAt = &mins, &at, &at, &at
	if err := repo.UpdateBookingStatus(ctx, cur, nil); err != nil {
		t.Fatal(err)
	}
	back, _ := repo.GetBookingByID(ctx, due.ID)
	if back.RunningLateMin == nil || *back.RunningLateMin != 20 || back.NoShowAt == nil || back.ArrivalPromptAt == nil {
		t.Errorf("columns lost: %+v", back)
	}

	// Mark the booking a no-show, give its slot away, then try to undo.
	back.Status = domain.BookingNoShow
	if err := repo.UpdateBookingStatus(ctx, back, nil); err != nil {
		t.Fatal(err)
	}
	mk("walk", "r1", "CONFIRMED", *due.StartAt) // a walk-in takes the freed slot
	undo, _ := repo.GetBookingByID(ctx, due.ID)
	undo.Status = domain.BookingConfirmed
	var overlap repointerfaces.ErrBookingOverlap
	if err := repo.UpdateBookingStatus(ctx, undo, nil); !errors.As(err, &overlap) {
		t.Fatalf("undo into a taken slot err = %v, want overlap", err)
	}
	if now2, _ := repo.GetBookingByID(ctx, due.ID); now2.Status != domain.BookingNoShow {
		t.Errorf("status = %s; the refused undo must change nothing", now2.Status)
	}
}

// A staff member's running services are counted, not their bookings, and the
// booking being started is not counted against itself.
func TestIntegration_Rules_CountInServiceByResource(t *testing.T) {
	db := setupRulesDB(t)
	repo := NewBookingRepository(db)
	ctx := context.Background()
	start := time.Date(2030, 6, 4, 10, 0, 0, 0, time.UTC)
	running := newBooking("run1", "r1", "", "IN_SERVICE", start)
	waiting := newBooking("wait1", "r1", "", "CHECKED_IN", start.Add(2*time.Hour))
	other := newBooking("run2", "r2", "", "IN_SERVICE", start)
	for _, b := range []*domain.Booking{running, waiting, other} {
		if err := repo.CreateBooking(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := repo.CountInServiceByResource(ctx, "r1", waiting.ID); err != nil || n != 1 {
		t.Errorf("r1 has one running service: n=%d err=%v", n, err)
	}
	if n, _ := repo.CountInServiceByResource(ctx, "r1", running.ID); n != 0 {
		t.Errorf("the running booking must not count against itself: n=%d", n)
	}
	if n, _ := repo.CountInServiceByResource(ctx, "r3", ""); n != 0 {
		t.Errorf("r3 is idle: n=%d", n)
	}
}
