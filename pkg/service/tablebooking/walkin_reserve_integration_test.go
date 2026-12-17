//go:build integration

package tablebooking

import (
	"context"
	"testing"
)

func TestWalkInReserve_KeepsSeatsBackFromOnlineOnly(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 20, "instant")
	if err := e.s.PutSettings(ctx, Settings{ShopID: e.shop, BookingMode: "instant", GraceMinutes: 15, Timezone: "Asia/Kolkata", WalkInReservePct: 25}, "t"); err != nil {
		t.Fatal(err)
	}
	// 25% of 20 = 5 covers are kept back: online guests can take 15.
	if _, err := e.book(15, "big", "k-res-1"); err != nil {
		t.Fatalf("online should get 15 of 20: %v", err)
	}
	_, err := e.book(1, "one-more", "k-res-2")
	if code(err) != CodeSlotFull {
		t.Fatalf("online got into the walk-in reserve: %v", err)
	}
	// Online guests see the reduced number, never the reserve.
	av, _ := e.s.Availability(ctx, e.shop, "2026-12-17", 1)
	if len(av) != 0 {
		t.Fatalf("slot still offered online with only the reserve left: %+v", av)
	}
	// The restaurant's own walk-ins can use the reserve.
	w, _, err := e.s.Create(ctx, CreateInput{ShopID: e.shop, CustomerName: "Walk", SlotID: e.slot, PartySize: 5, Source: SourceWalkIn, ActorID: e.shop})
	if err != nil || w == nil {
		t.Fatalf("walk-in could not use the reserve: %v", err)
	}
	if e.booked(t) != 20 {
		t.Fatalf("booked = %d, want 20", e.booked(t))
	}
	e.mustReconcile(t)
}

func TestWalkInReserve_ZeroByDefaultAndValidated(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 10, "instant")
	st, _ := e.s.GetSettings(ctx, e.shop)
	if st.WalkInReservePct != 0 {
		t.Fatalf("default reserve = %d", st.WalkInReservePct)
	}
	if _, err := e.book(10, "all", "k-res-3"); err != nil {
		t.Fatalf("without a reserve online may fill the slot: %v", err)
	}
	for _, bad := range []int{-1, 51, 100} {
		if err := e.s.PutSettings(ctx, Settings{ShopID: e.shop, BookingMode: "instant", GraceMinutes: 15, Timezone: "Asia/Kolkata", WalkInReservePct: bad}, "t"); err == nil {
			t.Fatalf("reserve %d accepted", bad)
		}
	}
}

func TestWalkInReserve_AlternativesAndChangesRespectIt(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 10, "instant")
	e.s.PutSettings(ctx, Settings{ShopID: e.shop, BookingMode: "instant", GraceMinutes: 15, Timezone: "Asia/Kolkata", WalkInReservePct: 30}, "t")
	b, err := e.book(7, "a", "k-res-4") // 10 - 3 reserved = 7 online
	if err != nil {
		t.Fatal(err)
	}
	// Growing the party into the reserve is refused as well.
	if _, err := e.s.Modify(ctx, b.ID, "a", 0, 8); code(err) != CodeSlotFull {
		t.Fatalf("modify into reserve: %v", err)
	}
	if _, err := e.s.Modify(ctx, b.ID, "a", 0, 6); err != nil {
		t.Fatalf("shrinking must work: %v", err)
	}
}
