package enquirymode

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func flags(d, c, s map[string]string) Flags {
	if d == nil {
		d = map[string]string{}
	}
	if c == nil {
		c = map[string]string{}
	}
	if s == nil {
		s = map[string]string{}
	}
	return Flags{Departments: d, Categories: c, SubCategories: s}
}

func TestResolve(t *testing.T) {
	food := map[string]string{"food": StoredAvailabilityOnly}
	cases := []struct {
		name    string
		f       Flags
		d, c, s string
		want    string
	}{
		{"nothing flagged is negotiation", flags(nil, nil, nil), "food", "pizza", "veg", Negotiation},
		{"department flagged covers everything under it", flags(food, nil, nil), "food", "pizza", "veg", Availability},
		{"another department is unaffected", flags(food, nil, nil), "electronics", "phones", "x", Negotiation},
		{"category flagged covers its sub-categories", flags(nil, map[string]string{"pizza": StoredAvailabilityOnly}, nil), "d", "pizza", "veg", Availability},
		{"sub-category flagged covers only itself", flags(nil, nil, map[string]string{"veg": StoredAvailabilityOnly}), "d", "c", "veg", Availability},
		{"a sibling sub-category is unaffected", flags(nil, nil, map[string]string{"veg": StoredAvailabilityOnly}), "d", "c", "nonveg", Negotiation},
		{"sub-category can opt back out of a flagged department", flags(food, nil, map[string]string{"packaged": StoredNegotiation}), "food", "c", "packaged", Negotiation},
		{"category can opt back out of a flagged department", flags(food, map[string]string{"grocery": StoredNegotiation}, nil), "food", "grocery", "s", Negotiation},
		{"most specific wins over a flagged category", flags(nil, map[string]string{"c": StoredAvailabilityOnly}, map[string]string{"s": StoredNegotiation}), "d", "c", "s", Negotiation},
		{"unknown stored value is ignored", flags(map[string]string{"d": "WHATEVER"}, nil, nil), "d", "c", "s", Negotiation},
		{"empty ids resolve to the default", flags(food, nil, nil), "", "", "", Negotiation},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.f.Resolve(tc.d, tc.c, tc.s); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNilResolverIsNegotiation(t *testing.T) {
	var r *Resolver
	if got := r.ModeFor(context.Background(), "a", "b", "c"); got != Negotiation {
		t.Errorf("got %q", got)
	}
	r.Invalidate() // must not panic
}

func TestResolverCachesAndReloads(t *testing.T) {
	var calls int32
	cur := flags(map[string]string{"food": StoredAvailabilityOnly}, nil, nil)
	r := NewWithLoader(func(context.Context) (Flags, error) {
		atomic.AddInt32(&calls, 1)
		return cur, nil
	}, time.Minute)
	now := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		if r.ModeFor(ctx, "food", "c", "s") != Availability {
			t.Fatal("expected availability")
		}
	}
	if calls != 1 {
		t.Fatalf("loader called %d times, want 1 (cached)", calls)
	}
	// An admin change is picked up after the ttl...
	cur = flags(nil, nil, nil)
	now = now.Add(2 * time.Minute)
	if r.ModeFor(ctx, "food", "c", "s") != Negotiation || calls != 2 {
		t.Fatalf("not reloaded after ttl (calls=%d)", calls)
	}
	// ...or at once after Invalidate.
	cur = flags(map[string]string{"food": StoredAvailabilityOnly}, nil, nil)
	r.Invalidate()
	if r.ModeFor(ctx, "food", "c", "s") != Availability || calls != 3 {
		t.Fatalf("not reloaded after Invalidate (calls=%d)", calls)
	}
}

func TestResolverKeepsLastGoodFlagsWhenReloadFails(t *testing.T) {
	var fail atomic.Bool
	var calls int32
	r := NewWithLoader(func(context.Context) (Flags, error) {
		atomic.AddInt32(&calls, 1)
		if fail.Load() {
			return Flags{}, errors.New("db down")
		}
		return flags(map[string]string{"food": StoredAvailabilityOnly}, nil, nil), nil
	}, time.Minute)
	now := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	ctx := context.Background()
	if r.ModeFor(ctx, "food", "", "") != Availability {
		t.Fatal("setup")
	}
	fail.Store(true)
	now = now.Add(2 * time.Minute)
	if got := r.ModeFor(ctx, "food", "", ""); got != Availability {
		t.Errorf("got %q; a failed reload must keep the last good flags", got)
	}
	before := calls
	r.ModeFor(ctx, "food", "", "")
	if calls != before {
		t.Error("a failing database must not be hit on every request")
	}
}

func TestResolverWithNoDataAndFailingDatabaseDefaultsToNegotiation(t *testing.T) {
	r := NewWithLoader(func(context.Context) (Flags, error) { return Flags{}, errors.New("db down") }, time.Minute)
	if got := r.ModeFor(context.Background(), "food", "c", "s"); got != Negotiation {
		t.Errorf("got %q", got)
	}
}
