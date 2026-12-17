//go:build integration

package tablebooking

import (
	"context"
	"testing"

	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
)

func withFeatures(t *testing.T, e *env) *shopfeatures.Store {
	t.Helper()
	st := shopfeatures.New(e.db)
	shopfeatures.SetDefault(st)
	t.Cleanup(func() { shopfeatures.SetDefault(nil) })
	return st
}

func tf(b bool) *bool { return &b }

func finishedVisit(t *testing.T, e *env, cust, key string) *Booking {
	return e.completed(t, cust, key)
}

func TestFeatures_TableBookingFollowsTheAdminSwitch(t *testing.T) {
	e := newEnv(t, 10, "instant")
	st := withFeatures(t, e)
	ctx := context.Background()
	if e.s.Allowed(ctx, e.shop) {
		t.Fatal("allowed with nothing enabled")
	}
	if err := e.s.SetAllowed(ctx, e.shop, true, "admin"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{shopfeatures.TableBooking, shopfeatures.TableBilling, shopfeatures.TableReviews, shopfeatures.TableWalkInReserve} {
		if !st.Enabled(ctx, e.shop, k) {
			t.Errorf("%s not on after enabling table booking", k)
		}
	}
	if !e.s.Allowed(ctx, e.shop) {
		t.Fatal("not allowed after the switch")
	}
	if err := e.s.SetAllowed(ctx, e.shop, false, "admin"); err != nil {
		t.Fatal(err)
	}
	if e.s.Allowed(ctx, e.shop) {
		t.Fatal("still allowed after switching off")
	}
}

func TestFeatures_BillingNeedsTheFeature(t *testing.T) {
	e := newEnv(t, 10, "instant")
	st := withFeatures(t, e)
	ctx := context.Background()
	b := finishedVisit(t, e, "c-bill", "k-feat-bill")
	st.SetOverride(ctx, e.shop, shopfeatures.TableBilling, tf(false), "a")
	if _, err := e.s.SetBill(ctx, b.ID, e.shop, 50000, "t"); code(err) != CodeFeatureDisabled {
		t.Fatalf("bill without the feature: %v", err)
	}
	st.SetOverride(ctx, e.shop, shopfeatures.TableBilling, tf(true), "a")
	if _, err := e.s.SetBill(ctx, b.ID, e.shop, 50000, "t"); err != nil {
		t.Fatalf("bill with the feature: %v", err)
	}
}

func TestFeatures_ReviewsNeedTheFeatureEverywhere(t *testing.T) {
	e := newEnv(t, 10, "instant")
	st := withFeatures(t, e)
	ctx := context.Background()
	b := finishedVisit(t, e, "c-rev", "k-feat-rev")
	st.SetOverride(ctx, e.shop, shopfeatures.TableReviews, tf(false), "a")
	if _, err := e.s.CreateReview(ctx, b.ID, "c-rev", 5, "great"); code(err) != CodeFeatureDisabled {
		t.Fatalf("review without the feature: %v", err)
	}
	mine, _ := e.s.MyBookings(ctx, "c-rev", "past")
	for _, m := range mine {
		if m.ID == b.ID && m.CanReview {
			t.Fatal("the guest is offered a review the restaurant does not take")
		}
	}
	st.SetOverride(ctx, e.shop, shopfeatures.TableReviews, tf(true), "a")
	r, err := e.s.CreateReview(ctx, b.ID, "c-rev", 5, "great")
	if err != nil {
		t.Fatal(err)
	}
	mine, _ = e.s.MyBookings(ctx, "c-rev", "past")
	for _, m := range mine {
		if m.ID == b.ID && (m.CanReview || !m.Reviewed) {
			t.Fatalf("after reviewing: %+v", m)
		}
	}
	// Switch it off again: existing reviews stop showing and replies stop.
	st.SetOverride(ctx, e.shop, shopfeatures.TableReviews, tf(false), "a")
	if _, err := e.s.ReplyToReview(ctx, r.ID, e.shop, "thanks"); code(err) != CodeFeatureDisabled {
		t.Fatalf("reply without the feature: %v", err)
	}
	sum, list, _ := e.s.ShopReviews(ctx, e.shop, 10, 0)
	if sum.Count != 0 || len(list) != 0 {
		t.Fatalf("reviews shown without the feature: %+v %v", sum, list)
	}
	if e.s.ReviewsEnabled(ctx, e.shop) {
		t.Fatal("ReviewsEnabled true without the feature")
	}
}

func TestFeatures_WalkInReserveNeedsTheFeature(t *testing.T) {
	e := newEnv(t, 20, "instant")
	st := withFeatures(t, e)
	ctx := context.Background()
	cfg := Settings{ShopID: e.shop, BookingMode: "instant", GraceMinutes: 15, Timezone: "Asia/Kolkata", WalkInReservePct: 25}
	st.SetOverride(ctx, e.shop, shopfeatures.TableWalkInReserve, tf(false), "a")
	if err := e.s.PutSettings(ctx, cfg, "t"); code(err) != CodeFeatureDisabled {
		t.Fatalf("setting a reserve without the feature: %v", err)
	}
	// With the feature, it is set and it works.
	st.SetOverride(ctx, e.shop, shopfeatures.TableWalkInReserve, tf(true), "a")
	if err := e.s.PutSettings(ctx, cfg, "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.book(16, "big", "k-feat-r1"); code(err) != CodeSlotFull {
		t.Fatalf("16 of 20 with a 25%% reserve: %v", err)
	}
	// The feature is withdrawn (plan lapsed): the saved reserve stops applying
	// instead of silently hiding seats, and other settings can still be saved.
	st.SetOverride(ctx, e.shop, shopfeatures.TableWalkInReserve, tf(false), "a")
	if _, err := e.book(16, "big", "k-feat-r2"); err != nil {
		t.Fatalf("a withdrawn reserve still holds seats back: %v", err)
	}
	if err := e.s.PutSettings(ctx, cfg, "t"); err != nil {
		t.Fatalf("saving unchanged settings without the feature: %v", err)
	}
	av, _ := e.s.Availability(ctx, e.shop, "2026-12-17", 4)
	for _, s := range av {
		if s.Capacity == 20 && s.Available != 4 {
			t.Fatalf("availability shows %d, want 20-16=4 with no reserve", s.Available)
		}
	}
}

func TestFeatures_NoStoreInstalledMeansEverythingOn(t *testing.T) {
	e := newEnv(t, 10, "instant")
	shopfeatures.SetDefault(nil)
	ctx := context.Background()
	b := finishedVisit(t, e, "c-x", "k-feat-x")
	if _, err := e.s.SetBill(ctx, b.ID, e.shop, 1000, "t"); err != nil {
		t.Fatalf("engine alone: %v", err)
	}
}
