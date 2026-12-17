//go:build integration

package tablebooking

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(120)
	down, _ := os.ReadFile("../../db/migrations/000075_table_booking.down.sql")
	down76, _ := os.ReadFile("../../db/migrations/000076_table_booking_notifications.down.sql")
	up76, err76 := os.ReadFile("../../db/migrations/000076_table_booking_notifications.up.sql")
	if err76 != nil {
		t.Fatal(err76)
	}
	down82, _ := os.ReadFile("../../db/migrations/000082_shop_features.down.sql")
	up82, err82 := os.ReadFile("../../db/migrations/000082_shop_features.up.sql")
	if err82 != nil {
		t.Fatal(err82)
	}
	down81, _ := os.ReadFile("../../db/migrations/000081_table_slot_meal.down.sql")
	up81, err81 := os.ReadFile("../../db/migrations/000081_table_slot_meal.up.sql")
	if err81 != nil {
		t.Fatal(err81)
	}
	down79, _ := os.ReadFile("../../db/migrations/000079_table_booking_bill.down.sql")
	up79, err79 := os.ReadFile("../../db/migrations/000079_table_booking_bill.up.sql")
	if err79 != nil {
		t.Fatal(err79)
	}
	down84, _ := os.ReadFile("../../db/migrations/000084_table_booking_auto_mode.down.sql")
	up84, err84 := os.ReadFile("../../db/migrations/000084_table_booking_auto_mode.up.sql")
	if err84 != nil {
		t.Fatal(err84)
	}
	down83, _ := os.ReadFile("../../db/migrations/000083_table_booking_accepting.down.sql")
	up83, err83 := os.ReadFile("../../db/migrations/000083_table_booking_accepting.up.sql")
	if err83 != nil {
		t.Fatal(err83)
	}
	down78, _ := os.ReadFile("../../db/migrations/000078_table_booking_walkin_reserve.down.sql")
	up78, err78 := os.ReadFile("../../db/migrations/000078_table_booking_walkin_reserve.up.sql")
	if err78 != nil {
		t.Fatal(err78)
	}
	down77, _ := os.ReadFile("../../db/migrations/000077_table_booking_reviews.down.sql")
	up77, err77 := os.ReadFile("../../db/migrations/000077_table_booking_reviews.up.sql")
	if err77 != nil {
		t.Fatal(err77)
	}
	up, err := os.ReadFile("../../db/migrations/000075_table_booking.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS shop_details (id varchar(32) primary key, shop_name text, city text)`,
		`ALTER TABLE shop_details ADD COLUMN IF NOT EXISTS admin_id varchar(32)`,
		`CREATE TABLE IF NOT EXISTS subscription_plans (id varchar(32) primary key, name text)`,
		`CREATE TABLE IF NOT EXISTS user_subscriptions (id varchar(32) primary key, user_id varchar(32), plan_id varchar(32), is_active boolean, start_date timestamptz, end_date timestamptz)`,
		string(down84), string(down83), string(down82), string(down81), string(down79), string(down78), string(down77), string(down76), string(down), string(up), string(up76), string(up77), string(up78), string(up79), string(up81), string(up82), string(up83), string(up84),
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatalf("%v", err)
		}
	}
	return db
}

// A fixed "now" well inside the booking window; slots are on the next day.
var testNow = time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

type env struct {
	s    *Service
	db   *gorm.DB
	shop string
	slot int64
}

// newEnv makes a restaurant with one slot (capacity cap) tomorrow 20:00 IST.
func newEnv(t *testing.T, capacity int, mode string) *env {
	t.Helper()
	db := testDB(t)
	s := New(db)
	s.SetClock(func() time.Time { return testNow })
	shop := fmt.Sprintf("shop-%d", time.Now().UnixNano())
	if err := s.PutSettings(context.Background(), Settings{ShopID: shop, BookingMode: mode, GraceMinutes: 15, Timezone: "Asia/Kolkata"}, "t"); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := db.Raw(`INSERT INTO table_slot_inventory (shop_id, slot_date, slot_time, capacity)
		VALUES (?, '2026-12-17', '20:00', ?) RETURNING id`, shop, capacity).Scan(&id).Error; err != nil {
		t.Fatal(err)
	}
	return &env{s: s, db: db, shop: shop, slot: id}
}

func (e *env) book(party int, cust, key string) (*Booking, error) {
	b, _, err := e.s.Create(context.Background(), CreateInput{
		ShopID: e.shop, CustomerID: cust, CustomerName: "Guest", CustomerPhone: "+919876543210",
		SlotID: e.slot, PartySize: party, IdempotencyKey: key,
	})
	return b, err
}

func (e *env) booked(t *testing.T) int {
	t.Helper()
	var n int
	e.db.Raw(`SELECT booked FROM table_slot_inventory WHERE id = ?`, e.slot).Scan(&n)
	return n
}

func (e *env) mustReconcile(t *testing.T) {
	t.Helper()
	mm, err := e.s.Reconcile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range mm {
		if m.ShopID == e.shop {
			t.Fatalf("booked out of sync with bookings: %+v", m)
		}
	}
}

// 50 parallel requests, capacity 10, party 2 → exactly 5 succeed.
func TestConcurrency_NoOverbooking(t *testing.T) {
	e := newEnv(t, 10, "instant")
	var ok, full, other int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := e.book(2, fmt.Sprintf("c%d", i), fmt.Sprintf("k-%s-%d", e.shop, i))
			switch {
			case err == nil:
				atomic.AddInt32(&ok, 1)
			case err.(*Error).Code == CodeSlotFull:
				atomic.AddInt32(&full, 1)
			default:
				atomic.AddInt32(&other, 1)
				t.Errorf("unexpected: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if ok != 5 || full != 45 || other != 0 {
		t.Fatalf("ok=%d full=%d other=%d, want 5/45/0", ok, full, other)
	}
	if got := e.booked(t); got != 10 {
		t.Fatalf("booked = %d, want 10", got)
	}
	e.mustReconcile(t)
}

// The same key sent 5 times in parallel → exactly 1 booking.
func TestIdempotency_ParallelSameKey(t *testing.T) {
	e := newEnv(t, 10, "instant")
	var wg sync.WaitGroup
	ids := make([]int64, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			b, err := e.book(2, "c1", "same-key-"+e.shop)
			if err != nil {
				t.Errorf("request %d: %v", i, err)
				return
			}
			ids[i] = b.ID
		}(i)
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] || id == 0 {
			t.Fatalf("ids differ: %v", ids)
		}
	}
	var n int
	e.db.Raw(`SELECT COUNT(*) FROM table_bookings WHERE shop_id = ?`, e.shop).Scan(&n)
	if n != 1 || e.booked(t) != 2 {
		t.Fatalf("bookings = %d booked = %d, want 1 and 2", n, e.booked(t))
	}
	// A different customer reusing the key is refused, not handed someone's booking.
	if _, err := e.book(2, "other", "same-key-"+e.shop); err == nil || err.(*Error).Code != CodeConflict {
		t.Fatalf("key reuse by another customer: %v", err)
	}
}

func TestSlotFull_SuggestsNearestAlternatives(t *testing.T) {
	e := newEnv(t, 2, "instant")
	for _, tm := range []string{"19:00", "19:30", "20:30", "21:00", "23:00"} {
		e.db.Exec(`INSERT INTO table_slot_inventory (shop_id, slot_date, slot_time, capacity) VALUES (?, '2026-12-17', ?, 4)`, e.shop, tm)
	}
	if _, err := e.book(2, "a", "k1-"+e.shop); err != nil {
		t.Fatal(err)
	}
	_, err := e.book(2, "b", "k2-"+e.shop)
	se, ok := err.(*Error)
	if !ok || se.Code != CodeSlotFull {
		t.Fatalf("err = %v", err)
	}
	alts := se.Details.(SlotFullDetails).Alternatives
	if len(alts) != 3 {
		t.Fatalf("alternatives = %d, want 3", len(alts))
	}
	want := map[string]bool{"19:30": true, "20:30": true}
	if !want[alts[0].Time] || !want[alts[1].Time] {
		t.Errorf("nearest first: %+v", alts)
	}
}

func TestBookingWindowAndPartyRules(t *testing.T) {
	e := newEnv(t, 10, "instant")
	if _, err := e.book(0, "a", "k-"+e.shop); err == nil || err.(*Error).Code != CodeInvalidInput {
		t.Errorf("party 0: %v", err)
	}
	if _, err := e.book(21, "a", "k21-"+e.shop); err == nil || err.(*Error).Code != CodeInvalidInput {
		t.Errorf("party 21: %v", err)
	}
	// Less than 30 minutes ahead.
	e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 14, 45, 0, 0, time.UTC) }) // 20:15 IST
	if _, err := e.book(2, "a", "kw-"+e.shop); err == nil || err.(*Error).Code != CodeNotAvailable {
		t.Errorf("too late: %v", err)
	}
	// More than 30 days ahead.
	e.s.SetClock(func() time.Time { return time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC) })
	if _, err := e.book(2, "a", "kf-"+e.shop); err == nil || err.(*Error).Code != CodeNotAvailable {
		t.Errorf("too early: %v", err)
	}
	if got := e.booked(t); got != 0 {
		t.Errorf("rejected bookings must not take covers, booked = %d", got)
	}
}

func TestStateMachine_AllTransitions(t *testing.T) {
	all := []string{StatusHeld, StatusPendingSeller, StatusConfirmed, StatusArrived, StatusSeated, StatusCompleted,
		StatusCancelledCustomer, StatusCancelledSeller, StatusDeclined, StatusExpired, StatusNoShow}
	want := map[string]map[string]bool{
		StatusHeld:          {StatusConfirmed: true, StatusExpired: true, StatusCancelledCustomer: true},
		StatusPendingSeller: {StatusConfirmed: true, StatusDeclined: true, StatusExpired: true, StatusCancelledCustomer: true, StatusCancelledSeller: true},
		StatusConfirmed:     {StatusArrived: true, StatusNoShow: true, StatusCancelledCustomer: true, StatusCancelledSeller: true},
		StatusArrived:       {StatusSeated: true, StatusCancelledCustomer: true, StatusCancelledSeller: true},
		StatusSeated:        {StatusCompleted: true},
	}
	for _, from := range all {
		for _, to := range all {
			if got := CanTransition(from, to); got != want[from][to] {
				t.Errorf("%s → %s = %v, want %v", from, to, got, want[from][to])
			}
		}
	}
}

func TestCoversReturnedOnEveryExitBeforeSeated(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		mode string
		path []string
		by   string
	}{
		{"customer cancels confirmed", "instant", []string{StatusCancelledCustomer}, ActorCustomer},
		{"seller cancels confirmed", "instant", []string{StatusCancelledSeller}, ActorSeller},
		{"arrived then cancelled", "instant", []string{StatusArrived, StatusCancelledSeller}, ActorSeller},
		{"no show", "instant", []string{StatusNoShow}, ActorSystem},
		{"declined", "manual", []string{StatusDeclined}, ActorSeller},
		{"expired", "manual", []string{StatusExpired}, ActorSystem},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, 10, c.mode)
			b, err := e.book(4, "c1", "k-"+e.shop)
			if err != nil {
				t.Fatal(err)
			}
			if e.booked(t) != 4 {
				t.Fatalf("booked after create = %d", e.booked(t))
			}
			// The slot is tomorrow; let the clock reach it so no-show is allowed.
			e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC) })
			for _, to := range c.path {
				owner := ""
				if c.by == ActorCustomer {
					owner = "c1"
				}
				if _, err := e.s.Transition(ctx, b.ID, to, c.by, "x", "", owner, ""); err != nil {
					t.Fatalf("→ %s: %v", to, err)
				}
			}
			if got := e.booked(t); got != 0 {
				t.Fatalf("booked after exit = %d, want 0", got)
			}
			e.mustReconcile(t)
			// A second exit must fail and must not return covers twice.
			if _, err := e.s.Transition(ctx, b.ID, StatusCancelledSeller, ActorSeller, "x", "", "", ""); err == nil ||
				err.(*Error).Code != CodeInvalidTransition {
				t.Fatalf("repeat exit: %v", err)
			}
			if got := e.booked(t); got != 0 {
				t.Fatalf("booked after repeat = %d", got)
			}
		})
	}
}

func TestSeatedAndCompletedKeepCovers(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 10, "instant")
	b, _ := e.book(3, "c1", "k-"+e.shop)
	for _, to := range []string{StatusArrived, StatusSeated, StatusCompleted} {
		if _, err := e.s.Transition(ctx, b.ID, to, ActorSeller, "s", "", "", e.shop); err != nil {
			t.Fatalf("→ %s: %v", to, err)
		}
	}
	if e.booked(t) != 3 {
		t.Fatalf("a served table keeps its covers, booked = %d", e.booked(t))
	}
	if _, err := e.s.Transition(ctx, b.ID, StatusCancelledSeller, ActorSeller, "s", "", "", ""); err == nil {
		t.Fatal("completed booking must not be cancellable")
	}
	e.mustReconcile(t)
}

func TestInstantVsManualMode(t *testing.T) {
	ctx := context.Background()
	inst := newEnv(t, 10, "instant")
	b, _ := inst.book(2, "c", "k-"+inst.shop)
	if b.Status != StatusConfirmed {
		t.Errorf("instant status = %s", b.Status)
	}
	man := newEnv(t, 10, "manual")
	m, _ := man.book(2, "c", "k-"+man.shop)
	if m.Status != StatusPendingSeller {
		t.Errorf("manual status = %s", m.Status)
	}
	if _, err := man.s.Transition(ctx, m.ID, StatusConfirmed, ActorSeller, "s", "", "", man.shop); err != nil {
		t.Fatal(err)
	}
	// Seller of another restaurant cannot act on it.
	if _, err := man.s.Transition(ctx, m.ID, StatusArrived, ActorSeller, "s", "", "", "someone-else"); err == nil ||
		err.(*Error).Code != CodeNotFound {
		t.Errorf("other shop: %v", err)
	}
}

func TestManualExpiry(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 10, "manual")
	b, _ := e.book(2, "c", "k-"+e.shop)
	if n, _ := e.s.ExpirePending(ctx); n != 0 {
		t.Fatalf("expired too early: %d", n)
	}
	// Backdate: created 11 minutes before "now".
	e.db.Exec(`UPDATE table_bookings SET created_at = ? WHERE id = ?`, testNow.Add(-11*time.Minute), b.ID)
	if n, _ := e.s.ExpirePending(ctx); n != 1 {
		t.Fatalf("expired = %d, want 1", n)
	}
	var st string
	e.db.Raw(`SELECT status FROM table_bookings WHERE id = ?`, b.ID).Scan(&st)
	if st != StatusExpired || e.booked(t) != 0 {
		t.Fatalf("status %s booked %d", st, e.booked(t))
	}
	var outbox int
	e.db.Raw(`SELECT COUNT(*) FROM table_outbox_events WHERE aggregate_id = ? AND event_type = 'booking.expired'`, b.ID).Scan(&outbox)
	if outbox != 1 {
		t.Errorf("expired outbox rows = %d", outbox)
	}
}

func TestAutoNoShow(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 10, "instant")
	arrived, _ := e.book(2, "a", "ka-"+e.shop)
	missed, _ := e.book(3, "b", "kb-"+e.shop)
	// Slot is 20:00 IST = 14:30 UTC on the 17th. 14 min after: still inside the 15 minute grace.
	e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 14, 44, 0, 0, time.UTC) })
	if _, err := e.s.Transition(ctx, arrived.ID, StatusArrived, ActorSeller, "s", "", "", e.shop); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.s.AutoNoShow(ctx); n != 0 {
		t.Fatalf("no-show after 14 min: %d", n)
	}
	e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 15, 1, 0, 0, time.UTC) }) // 31 min
	if n, _ := e.s.AutoNoShow(ctx); n != 1 {
		t.Fatalf("no-shows = %d, want 1 (only the one who never arrived)", n)
	}
	var st string
	e.db.Raw(`SELECT status FROM table_bookings WHERE id = ?`, missed.ID).Scan(&st)
	if st != StatusNoShow {
		t.Errorf("missed = %s", st)
	}
	e.db.Raw(`SELECT status FROM table_bookings WHERE id = ?`, arrived.ID).Scan(&st)
	if st != StatusArrived {
		t.Errorf("arrived guest must be left alone, got %s", st)
	}
	if e.booked(t) != 2 {
		t.Errorf("booked = %d, want 2 (no-show returned its 3)", e.booked(t))
	}
	e.mustReconcile(t)
}

func TestGraceDecidesWhenANoShowIsReleased(t *testing.T) {
	ctx := context.Background()
	run := func(grace int, atMin int) int {
		e := newEnv(t, 10, "instant")
		if err := e.s.PutSettings(ctx, Settings{ShopID: e.shop, BookingMode: "instant", GraceMinutes: grace, Timezone: "Asia/Kolkata"}, "t"); err != nil {
			t.Fatal(err)
		}
		e.book(2, "a", "k-"+e.shop)
		// Slot is 2026-12-17 20:00 IST = 14:30 UTC.
		e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 14, 30+atMin, 0, 0, time.UTC) })
		n, _ := e.s.AutoNoShow(ctx)
		return n
	}
	if run(15, 14) != 0 {
		t.Fatal("released before the 15 minute grace ended")
	}
	if run(15, 15) != 1 {
		t.Fatal("not released when the 15 minute grace ended")
	}
	if run(20, 19) != 0 || run(20, 20) != 1 {
		t.Fatal("a 20 minute grace must release at 20")
	}
	// Grace outside 5–20 is refused: no guest should hold a table longer.
	e := newEnv(t, 10, "instant")
	for _, bad := range []int{0, 4, 21, 30, 120} {
		if err := e.s.PutSettings(ctx, Settings{ShopID: e.shop, BookingMode: "instant", GraceMinutes: bad, Timezone: "Asia/Kolkata"}, "t"); err == nil {
			t.Fatalf("grace %d accepted", bad)
		}
	}
}

func TestCancelLateRecorded(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 10, "instant")
	early, _ := e.book(2, "a", "ka-"+e.shop)
	late, _ := e.book(2, "b", "kb-"+e.shop)
	// 20:00 IST = 14:30 UTC. At 13:00 UTC (90 min before) cancelling is free.
	e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 13, 0, 0, 0, time.UTC) })
	if _, err := e.s.Transition(ctx, early.ID, StatusCancelledCustomer, ActorCustomer, "a", "", "a", ""); err != nil {
		t.Fatal(err)
	}
	e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC) }) // 30 min before
	if _, err := e.s.Transition(ctx, late.ID, StatusCancelledCustomer, ActorCustomer, "b", "", "b", ""); err != nil {
		t.Fatal(err)
	}
	var l1, l2 bool
	e.db.Raw(`SELECT late_cancel FROM table_bookings WHERE id = ?`, early.ID).Scan(&l1)
	e.db.Raw(`SELECT late_cancel FROM table_bookings WHERE id = ?`, late.ID).Scan(&l2)
	if l1 || !l2 {
		t.Errorf("late flags early=%v late=%v", l1, l2)
	}
	if e.booked(t) != 0 {
		t.Errorf("late cancellation still frees covers, booked = %d", e.booked(t))
	}
	// Someone else's booking cannot be cancelled.
	other, _ := e.book(2, "c", "kc-"+e.shop)
	if _, err := e.s.Transition(ctx, other.ID, StatusCancelledCustomer, ActorCustomer, "z", "", "z", ""); err == nil {
		t.Error("cancelled another customer's booking")
	}
}

func TestModify_TakesNewBeforeReleasingOld(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 6, "instant")
	var other int64
	e.db.Raw(`INSERT INTO table_slot_inventory (shop_id, slot_date, slot_time, capacity) VALUES (?, '2026-12-17', '21:00', 2) RETURNING id`, e.shop).Scan(&other)
	b, _ := e.book(4, "c", "k-"+e.shop)

	// Party 4 → 6 in the same slot (needs 2 more: fits).
	if _, err := e.s.Modify(ctx, b.ID, "c", 0, 6); err != nil {
		t.Fatal(err)
	}
	if e.booked(t) != 6 {
		t.Fatalf("booked = %d", e.booked(t))
	}
	// Move to the 2-seat slot with party 6: fails and the original stays intact.
	_, err := e.s.Modify(ctx, b.ID, "c", other, 6)
	if err == nil || err.(*Error).Code != CodeSlotFull {
		t.Fatalf("modify into a full slot: %v", err)
	}
	var st string
	var sl int64
	e.db.Raw(`SELECT status, slot_id FROM table_bookings WHERE id = ?`, b.ID).Row().Scan(&st, &sl)
	if st != StatusConfirmed || sl != e.slot || e.booked(t) != 6 {
		t.Fatalf("failed modify must leave the booking alone: %s slot %d booked %d", st, sl, e.booked(t))
	}
	// Party 6 → 2 and into the other slot.
	if _, err := e.s.Modify(ctx, b.ID, "c", other, 2); err != nil {
		t.Fatal(err)
	}
	var ob int
	e.db.Raw(`SELECT booked FROM table_slot_inventory WHERE id = ?`, other).Scan(&ob)
	if e.booked(t) != 0 || ob != 2 {
		t.Fatalf("after move old=%d new=%d", e.booked(t), ob)
	}
	e.mustReconcile(t)
	// Not the owner.
	if _, err := e.s.Modify(ctx, b.ID, "stranger", 0, 2); err == nil {
		t.Error("modified someone else's booking")
	}
}

func TestInventoryGeneration_IdempotentAndKeepsBooked(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	s := New(db)
	s.SetClock(func() time.Time { return testNow })
	shop := fmt.Sprintf("gen-%d", time.Now().UnixNano())
	s.PutSettings(ctx, Settings{ShopID: shop, BookingMode: "instant", GraceMinutes: 15, Timezone: "Asia/Kolkata"}, "t")
	if err := s.PutTemplates(ctx, shop, []Template{{MealPeriod: "dinner", DaysOfWeek: []int{0, 1, 2, 3, 4, 5, 6},
		StartTime: "19:00", EndTime: "22:00", SlotMinutes: 30, CoversPerSlot: 8}}, "t"); err != nil {
		t.Fatal(err)
	}
	var total int
	db.Raw(`SELECT COUNT(*) FROM table_slot_inventory WHERE shop_id = ?`, shop).Scan(&total)
	if total != 31*6 { // 31 days (today..+30) × 6 half-hour slots
		t.Fatalf("rows = %d, want %d", total, 31*6)
	}
	slots, _ := s.Availability(ctx, shop, "2026-12-17", 2)
	b, _, err := s.Create(ctx, CreateInput{ShopID: shop, CustomerID: "c", CustomerName: "G", CustomerPhone: "+919876543210",
		SlotID: slots[0].ID, PartySize: 3, IdempotencyKey: "gen-k-" + shop})
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.GenerateInventory(ctx, shop, 30)
	if err != nil || n != 0 {
		t.Fatalf("re-run created %d rows (err %v)", n, err)
	}
	var booked int
	db.Raw(`SELECT booked FROM table_slot_inventory WHERE id = ?`, b.SlotID).Scan(&booked)
	if booked != 3 {
		t.Fatalf("re-run changed booked to %d", booked)
	}
	// Editing templates keeps the slot with a booking and rebuilds the rest.
	if err := s.PutTemplates(ctx, shop, []Template{{DaysOfWeek: []int{0, 1, 2, 3, 4, 5, 6},
		StartTime: "12:00", EndTime: "14:00", SlotMinutes: 30, CoversPerSlot: 4}}, "t"); err != nil {
		t.Fatal(err)
	}
	db.Raw(`SELECT booked FROM table_slot_inventory WHERE id = ?`, b.SlotID).Scan(&booked)
	if booked != 3 {
		t.Fatalf("template edit lost a booked slot: %d", booked)
	}
	day, _ := s.SlotsForDay(ctx, shop, "2026-12-18")
	if len(day) != 4 || day[0].Time != "12:00" {
		t.Fatalf("rebuilt day = %+v", day)
	}
}

func TestOverrides(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 10, "instant")
	e.book(6, "c", "k-"+e.shop)

	err := e.s.ApplyOverride(ctx, e.shop, Override{Type: "set_capacity", SlotID: e.slot, Capacity: 4}, "s")
	if err == nil || err.(*Error).Code != CodeCapacityBelowBooks {
		t.Fatalf("capacity below booked: %v", err)
	}
	if err := e.s.ApplyOverride(ctx, e.shop, Override{Type: "set_capacity", SlotID: e.slot, Capacity: 8}, "s"); err != nil {
		t.Fatal(err)
	}
	if err := e.s.ApplyOverride(ctx, e.shop, Override{Type: "pause_slot", SlotID: e.slot}, "s"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.book(1, "d", "k2-"+e.shop); err == nil || err.(*Error).Code != CodeSlotFull {
		t.Fatalf("paused slot accepted a booking: %v", err)
	}
	e.s.ApplyOverride(ctx, e.shop, Override{Type: "resume_slot", SlotID: e.slot}, "s")
	if _, err := e.book(1, "d", "k3-"+e.shop); err != nil {
		t.Fatalf("resumed slot: %v", err)
	}
	e.s.ApplyOverride(ctx, e.shop, Override{Type: "block_date", Date: "2026-12-17"}, "s")
	if slots, _ := e.s.Availability(ctx, e.shop, "2026-12-17", 1); len(slots) != 0 {
		t.Fatalf("blocked day still offers %d slots", len(slots))
	}
	e.s.ApplyOverride(ctx, e.shop, Override{Type: "unblock_date", Date: "2026-12-17"}, "s")
	if slots, _ := e.s.Availability(ctx, e.shop, "2026-12-17", 1); len(slots) != 1 {
		t.Fatalf("unblocked day offers %d slots", len(slots))
	}
	var audits int
	e.db.Raw(`SELECT COUNT(*) FROM table_audit_log WHERE action LIKE 'override.%'`).Scan(&audits)
	if audits < 5 {
		t.Errorf("audit rows = %d", audits)
	}
	// Another shop's slot cannot be touched.
	if err := e.s.ApplyOverride(ctx, "other-shop", Override{Type: "pause_slot", SlotID: e.slot}, "s"); err == nil {
		t.Error("overrode another restaurant's slot")
	}
}

func TestReconcileDetectsDrift(t *testing.T) {
	e := newEnv(t, 10, "instant")
	e.book(2, "c", "k-"+e.shop)
	e.mustReconcile(t)
	e.db.Exec(`UPDATE table_slot_inventory SET booked = 7 WHERE id = ?`, e.slot)
	mm, _ := e.s.Reconcile(context.Background())
	found := false
	for _, m := range mm {
		if m.SlotID == e.slot && m.Booked == 7 && m.Expected == 2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("drift not reported: %+v", mm)
	}
}

func TestWalkInAndListAndMask(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 10, "manual")
	w, _, err := e.s.Create(ctx, CreateInput{ShopID: e.shop, CustomerName: "Walker", CustomerPhone: "+919812345678",
		SlotID: e.slot, PartySize: 2, Source: SourceWalkIn, ActorID: "seller"})
	if err != nil {
		t.Fatal(err)
	}
	if w.Status != StatusArrived {
		t.Errorf("walk-in status %s", w.Status)
	}
	list, _ := e.s.ListForDay(ctx, e.shop, "2026-12-17")
	if len(list) != 1 || list[0].CustomerPhone != "+919812345678" {
		t.Fatalf("list %+v", list)
	}
	e.s.SetClock(func() time.Time { return testNow.AddDate(0, 0, 3) })
	list, _ = e.s.ListForDay(ctx, e.shop, "2026-12-17")
	if list[0].CustomerPhone == "+919812345678" || list[0].CustomerPhone[len(list[0].CustomerPhone)-4:] != "5678" {
		t.Errorf("phone not masked after 24h: %s", list[0].CustomerPhone)
	}
}

func TestNoShowFlagAfterThree(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 50, "instant")
	for i := 0; i < 3; i++ {
		e.db.Exec(`INSERT INTO table_bookings (code, shop_id, slot_id, customer_phone, party_size, status, source)
			VALUES (?, ?, ?, '+919876543210', 2, 'NO_SHOW', 'app')`, fmt.Sprintf("NS%d%s", i, e.shop[len(e.shop)-4:]), e.shop, e.slot)
	}
	e.book(2, "c", "k-"+e.shop)
	list, _ := e.s.ListForDay(ctx, e.shop, "2026-12-17")
	flagged := false
	for _, b := range list {
		if b.NoShowFlag {
			flagged = true
		}
	}
	if !flagged {
		t.Error("guest with 3 no-shows in 90 days is not flagged")
	}
}

func TestReportAndAccess(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 20, "instant")
	a, _ := e.book(2, "a", "ka-"+e.shop)
	e.book(3, "b", "kb-"+e.shop)
	e.s.Transition(ctx, a.ID, StatusCancelledSeller, ActorSeller, "s", "", "", e.shop)
	rep, err := e.s.Report(ctx, e.shop, "2026-12-01", "2026-12-31")
	if err != nil || len(rep) != 1 || rep[0].Bookings != 1 || rep[0].Covers != 3 || rep[0].Cancellations != 1 {
		t.Fatalf("report %+v err %v", rep, err)
	}
	if e.s.Allowed(ctx, e.shop) {
		t.Error("a shop is off until the admin enables it")
	}
	if err := e.s.SetAllowed(ctx, e.shop, true, "admin"); err != nil {
		t.Fatal(err)
	}
	if !e.s.Allowed(ctx, e.shop) {
		t.Error("enabled shop must be allowed straight away")
	}
}
