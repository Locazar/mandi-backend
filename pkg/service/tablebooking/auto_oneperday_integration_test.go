//go:build integration

package tablebooking

import (
	"context"
	"testing"
)

func bookFor(e *env, cust string, slot int64, party int, key string) (*Booking, error) {
	b, _, err := e.s.Create(context.Background(), CreateInput{
		ShopID: e.shop, CustomerID: cust, CustomerName: "G", CustomerPhone: "+919876543210",
		SlotID: slot, PartySize: party, IdempotencyKey: key,
	})
	return b, err
}

func TestAuto_ManyGuestsOneTimeNoAcceptNoLimit(t *testing.T) {
	e := newEnv(t, 4, "auto") // a 4-seat time
	ctx := context.Background()
	for i := 0; i < 8; i++ { // 8 parties of 3 = 24 guests on a 4-seat time
		b, err := bookFor(e, "cust-"+string(rune('a'+i)), e.slot, 3, "auto-k-"+string(rune('a'+i))+e.shop)
		if err != nil {
			t.Fatalf("guest %d refused: %v", i, err)
		}
		if b.Status != StatusConfirmed {
			t.Fatalf("guest %d status %s, want CONFIRMED (nothing to accept)", i, b.Status)
		}
	}
	if e.booked(t) != 24 {
		t.Fatalf("booked %d, want 24", e.booked(t))
	}
	e.mustReconcile(t)
	// The time is still offered to the next guest.
	sl, err := e.s.DayTimes(ctx, e.shop, "2026-12-17", 6)
	if err != nil || len(sl) != 1 || sl[0].Bookable == nil || !*sl[0].Bookable {
		t.Fatalf("auto time should stay bookable: %v %+v", err, sl)
	}
	av, _ := e.s.Availability(ctx, e.shop, "2026-12-17", 6)
	if len(av) != 1 {
		t.Fatalf("availability hides an auto time: %v", av)
	}
	// A restaurant on instant mode still refuses past its seats.
	i := newEnv(t, 4, "instant")
	if _, err := bookFor(i, "c1", i.slot, 3, "i1"+i.shop); err != nil {
		t.Fatal(err)
	}
	if _, err := bookFor(i, "c2", i.slot, 3, "i2"+i.shop); err == nil {
		t.Fatal("instant mode must still stop at the seat limit")
	}
}

func TestOnePerDay_CancelFirstToBookAnotherTime(t *testing.T) {
	e := newEnv(t, 10, "instant")
	ctx := context.Background()
	var other, tomorrow int64
	e.db.Raw(`INSERT INTO table_slot_inventory (shop_id, slot_date, slot_time, capacity) VALUES (?, '2026-12-17','21:00', 10) RETURNING id`, e.shop).Scan(&other)
	e.db.Raw(`INSERT INTO table_slot_inventory (shop_id, slot_date, slot_time, capacity) VALUES (?, '2026-12-18','20:00', 10) RETURNING id`, e.shop).Scan(&tomorrow)

	first, err := bookFor(e, "guest", e.slot, 2, "d1"+e.shop)
	if err != nil {
		t.Fatal(err)
	}
	// A different time the same day is refused, and says which booking is in the way.
	_, err = bookFor(e, "guest", other, 2, "d2"+e.shop)
	te, ok := err.(*Error)
	if !ok || te.Code != CodeAlreadyBooked {
		t.Fatalf("second booking that day = %v, want %s", err, CodeAlreadyBooked)
	}
	ex := te.Details.(map[string]any)["existing"].(map[string]any)
	if ex["id"].(int64) != first.ID || ex["time"] != "20:00" {
		t.Fatalf("details %v", ex)
	}
	// Retrying the first booking (same key) is still a clean replay.
	if _, replay, err := e.s.Create(ctx, CreateInput{ShopID: e.shop, CustomerID: "guest", CustomerName: "G", CustomerPhone: "+919876543210", SlotID: e.slot, PartySize: 2, IdempotencyKey: "d1" + e.shop}); err != nil || !replay {
		t.Fatalf("replay = %v %v", replay, err)
	}
	// Other guests, other days and walk-ins are not affected.
	if _, err := bookFor(e, "someone-else", other, 2, "d3"+e.shop); err != nil {
		t.Fatalf("another guest refused: %v", err)
	}
	if _, err := bookFor(e, "guest", tomorrow, 2, "d4"+e.shop); err != nil {
		t.Fatalf("next day refused: %v", err)
	}
	// Cancel the first, then the other time works.
	if _, err := e.s.Transition(ctx, first.ID, StatusCancelledCustomer, ActorCustomer, "guest", "", "guest", ""); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := bookFor(e, "guest", other, 2, "d2"+e.shop+"b"); err != nil {
		t.Fatalf("after cancelling: %v", err)
	}
}
