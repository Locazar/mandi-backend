//go:build integration

package tablebooking

import (
	"context"
	"testing"
)

func TestBill_OnlyOnceSeatedBoundedAndCorrectable(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 10, "instant")
	b, err := e.book(2, "cust-bill", "k-bill-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.SetBill(ctx, b.ID, e.shop, 50000, "t"); code(err) != CodeInvalidTransition {
		t.Fatalf("bill before the guests are seated: %v", err)
	}
	for _, to := range []string{StatusArrived, StatusSeated} {
		if _, err := e.s.Transition(ctx, b.ID, to, ActorSeller, "", "", "", e.shop); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []int64{0, -5, MaxBillMinor + 1} {
		if _, err := e.s.SetBill(ctx, b.ID, e.shop, bad, "t"); code(err) != CodeInvalidInput {
			t.Fatalf("bill %d: %v", bad, err)
		}
	}
	if _, err := e.s.SetBill(ctx, b.ID, "someone-elses-shop", 50000, "t"); code(err) != CodeNotFound {
		t.Fatalf("other shop: %v", err)
	}
	got, err := e.s.SetBill(ctx, b.ID, e.shop, 125050, "t")
	if err != nil || got.BillAmountMinor == nil || *got.BillAmountMinor != 125050 {
		t.Fatalf("bill = %+v, %v", got, err)
	}
	// Completed visits can still be corrected.
	if _, err := e.s.Transition(ctx, b.ID, StatusCompleted, ActorSeller, "", "", "", e.shop); err != nil {
		t.Fatal(err)
	}
	if got, err = e.s.SetBill(ctx, b.ID, e.shop, 130000, "t"); err != nil || *got.BillAmountMinor != 130000 {
		t.Fatalf("correction = %+v, %v", got, err)
	}
	list, _ := e.s.ListForDay(ctx, e.shop, "2026-12-17")
	if len(list) != 1 || list[0].BillAmountMinor == nil || *list[0].BillAmountMinor != 130000 {
		t.Fatalf("day list = %+v", list)
	}
}
