package usecase

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

func slotsAt(h int) []ucinterfaces.AvailabilitySlot {
	return []ucinterfaces.AvailabilitySlot{{Start: time.Date(2030, 6, 4, h, 0, 0, 0, time.UTC), ResourceID: "r1"}}
}

func TestAvailCache_ACrowdAskingTheSameThingComputesOnce(t *testing.T) {
	c := newAvailabilityCache()
	var runs int64
	compute := func(context.Context) ([]ucinterfaces.AvailabilitySlot, error) {
		atomic.AddInt64(&runs, 1)
		time.Sleep(30 * time.Millisecond) // slow enough for everyone to arrive meanwhile
		return slotsAt(10), nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 500; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := c.get(context.Background(), "shop", "k", compute)
			if err != nil || len(got) != 1 {
				t.Errorf("got %v %v", got, err)
			}
		}()
	}
	wg.Wait()
	if runs != 1 {
		t.Fatalf("500 identical concurrent reads ran the computation %d times, want 1", runs)
	}
}

func TestAvailCache_ADifferentQuestionIsComputedSeparately(t *testing.T) {
	c := newAvailabilityCache()
	var runs int64
	compute := func(context.Context) ([]ucinterfaces.AvailabilitySlot, error) {
		atomic.AddInt64(&runs, 1)
		return slotsAt(10), nil
	}
	_, _ = c.get(context.Background(), "shop", "day1", compute)
	_, _ = c.get(context.Background(), "shop", "day2", compute)
	_, _ = c.get(context.Background(), "shop", "day1", compute)
	if runs != 2 {
		t.Fatalf("runs = %d, want 2 (day1 once, day2 once)", runs)
	}
}

func TestAvailCache_AChangeToTheShopShowsAtOnce(t *testing.T) {
	c := newAvailabilityCache()
	n := 10
	compute := func(context.Context) ([]ucinterfaces.AvailabilitySlot, error) { n++; return slotsAt(n), nil }
	first, _ := c.get(context.Background(), "shop", "k", compute)
	again, _ := c.get(context.Background(), "shop", "k", compute)
	if first[0].Start != again[0].Start {
		t.Fatal("within the lifetime the same answer is reused")
	}
	c.invalidate("shop") // a booking was made / cancelled / a block added
	fresh, _ := c.get(context.Background(), "shop", "k", compute)
	if fresh[0].Start == first[0].Start {
		t.Fatal("after a change the next read must be recomputed")
	}
	// another shop is unaffected by this shop's change
	other1, _ := c.get(context.Background(), "other", "k2", compute)
	c.invalidate("shop")
	other2, _ := c.get(context.Background(), "other", "k2", compute)
	if other1[0].Start != other2[0].Start {
		t.Fatal("a change at one shop must not throw away another shop's entries")
	}
}

func TestAvailCache_AnAnswerExpires(t *testing.T) {
	c := newAvailabilityCache()
	now := time.Now()
	c.now = func() time.Time { return now }
	n := 10
	compute := func(context.Context) ([]ucinterfaces.AvailabilitySlot, error) { n++; return slotsAt(n), nil }
	a, _ := c.get(context.Background(), "shop", "k", compute)
	now = now.Add(availabilityTTL + time.Second)
	b, _ := c.get(context.Background(), "shop", "k", compute)
	if a[0].Start == b[0].Start {
		t.Fatal("an answer older than the lifetime must be recomputed")
	}
}

func TestAvailCache_FailuresAreNeverKept(t *testing.T) {
	c := newAvailabilityCache()
	calls := 0
	compute := func(context.Context) ([]ucinterfaces.AvailabilitySlot, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("db down")
		}
		return slotsAt(10), nil
	}
	if _, err := c.get(context.Background(), "shop", "k", compute); err == nil {
		t.Fatal("first call should fail")
	}
	if got, err := c.get(context.Background(), "shop", "k", compute); err != nil || len(got) != 1 {
		t.Fatalf("the next call must try again, got %v %v", got, err)
	}
}

func TestAvailCache_CallersCannotChangeTheSharedAnswer(t *testing.T) {
	c := newAvailabilityCache()
	compute := func(context.Context) ([]ucinterfaces.AvailabilitySlot, error) { return slotsAt(10), nil }
	a, _ := c.get(context.Background(), "shop", "k", compute)
	a[0].ResourceID = "tampered"
	b, _ := c.get(context.Background(), "shop", "k", compute)
	if b[0].ResourceID != "r1" {
		t.Fatal("a caller changing its copy must not change what others get")
	}
}

func TestAvailCache_NilCacheJustComputes(t *testing.T) {
	var c *availabilityCache
	got, err := c.get(context.Background(), "shop", "k", func(context.Context) ([]ucinterfaces.AvailabilitySlot, error) { return slotsAt(9), nil })
	if err != nil || len(got) != 1 {
		t.Fatal("a nil cache must compute directly")
	}
	c.invalidate("shop") // must not panic
}
