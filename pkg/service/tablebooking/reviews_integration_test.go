//go:build integration

package tablebooking

import (
	"context"
	"strings"
	"testing"
	"time"
)

func (e *env) completed(t *testing.T, cust, key string) *Booking {
	t.Helper()
	b, err := e.book(2, cust, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, to := range []string{StatusArrived, StatusSeated, StatusCompleted} {
		if _, err := e.s.Transition(ctx, b.ID, to, ActorSeller, "", "", "", e.shop); err != nil {
			t.Fatalf("%s: %v", to, err)
		}
	}
	return b
}

func code(err error) string {
	if e, ok := err.(*Error); ok {
		return e.Code
	}
	return ""
}

func TestReview_OnlyAfterVisitOnlyOnceOnlyOwner(t *testing.T) {
	e := newEnv(t, 10, "instant")
	ctx := context.Background()
	open, err := e.book(2, "cust-r1", "k-rev-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.CreateReview(ctx, open.ID, "cust-r1", 5, "great"); code(err) != CodeInvalidTransition {
		t.Fatalf("review before visit: %v", err)
	}
	done := e.completed(t, "cust-r2", "k-rev-2")
	if _, err := e.s.CreateReview(ctx, done.ID, "someone-else", 5, ""); code(err) != CodeNotFound {
		t.Fatalf("other customer: %v", err)
	}
	for _, bad := range []int{0, 6, -1} {
		if _, err := e.s.CreateReview(ctx, done.ID, "cust-r2", bad, ""); code(err) != CodeInvalidInput {
			t.Fatalf("rating %d: %v", bad, err)
		}
	}
	if _, err := e.s.CreateReview(ctx, done.ID, "cust-r2", 4, strings.Repeat("x", MaxReviewChars+1)); code(err) != CodeInvalidInput {
		t.Fatalf("long comment: %v", err)
	}
	r, err := e.s.CreateReview(ctx, done.ID, "cust-r2", 4, "  Lovely  ")
	if err != nil || r.Comment != "Lovely" || r.Rating != 4 {
		t.Fatalf("review = %+v, %v", r, err)
	}
	if _, err := e.s.CreateReview(ctx, done.ID, "cust-r2", 1, "again"); code(err) != CodeConflict {
		t.Fatalf("second review: %v", err)
	}
	mine, _ := e.s.MyBookings(ctx, "cust-r2", "past")
	found := false
	for _, b := range mine {
		if b.ID == done.ID {
			found = true
			if !b.Reviewed {
				t.Fatalf("booking not marked reviewed")
			}
		}
	}
	if !found {
		t.Fatalf("completed booking missing from past list")
	}
}

func TestReview_WindowCloses(t *testing.T) {
	e := newEnv(t, 10, "instant")
	done := e.completed(t, "cust-r3", "k-rev-3")
	e.s.SetClock(func() time.Time { return testNow.AddDate(0, 0, 60) })
	if _, err := e.s.CreateReview(context.Background(), done.ID, "cust-r3", 5, ""); code(err) != CodeConflict {
		t.Fatalf("late review: %v", err)
	}
}

func TestReview_SummaryAndReply(t *testing.T) {
	e := newEnv(t, 10, "instant")
	ctx := context.Background()
	a := e.completed(t, "cust-r4", "k-rev-4")
	b := e.completed(t, "cust-r5", "k-rev-5")
	if _, err := e.s.CreateReview(ctx, a.ID, "cust-r4", 5, "Superb"); err != nil {
		t.Fatal(err)
	}
	rv, err := e.s.CreateReview(ctx, b.ID, "cust-r5", 2, "Slow")
	if err != nil {
		t.Fatal(err)
	}
	sum, list, err := e.s.ShopReviews(ctx, e.shop, 20, 0)
	if err != nil || sum.Count != 2 || sum.Average != 3.5 || sum.Breakdown[5] != 1 || sum.Breakdown[2] != 1 {
		t.Fatalf("summary = %+v, %v", sum, err)
	}
	if len(list) != 2 || list[0].Comment != "Slow" || list[0].CustomerName != "Guest" {
		t.Fatalf("list = %+v", list)
	}
	if _, err := e.s.ReplyToReview(ctx, rv.ID, "another-shop", "hi"); code(err) != CodeNotFound {
		t.Fatalf("reply from other shop: %v", err)
	}
	if _, err := e.s.ReplyToReview(ctx, rv.ID, e.shop, "   "); code(err) != CodeInvalidInput {
		t.Fatalf("empty reply: %v", err)
	}
	got, err := e.s.ReplyToReview(ctx, rv.ID, e.shop, "Sorry about the wait")
	if err != nil || got.Reply != "Sorry about the wait" || got.RepliedAt == nil {
		t.Fatalf("reply = %+v, %v", got, err)
	}
}

func TestShortName(t *testing.T) {
	for in, want := range map[string]string{"": "Guest", "Asha": "Asha", "Asha Kumar": "Asha K.", "asha kumar singh": "asha S."} {
		if got := shortName(in); got != want {
			t.Errorf("shortName(%q) = %q, want %q", in, got, want)
		}
	}
}
