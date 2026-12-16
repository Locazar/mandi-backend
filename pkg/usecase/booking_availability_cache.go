package usecase

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// availabilityTTL is how long a computed day of slots is reused. It only
// bounds how stale a *display* can be: creating a booking always re-checks the
// real state (and the database's no-overlap rule has the final say), so a
// customer who picks a time that has just gone gets "just taken" plus fresh
// alternatives, never a double booking.
const availabilityTTL = 3 * time.Second

// availabilityCache serves identical availability questions from one
// computation. When a crowd opens the same shop's booking page together (every
// visitor asks for the same 7 days) the work is done once per day, not once per
// visitor: in the load test 7000 reads took 11 s before, and the page was
// frozen for everyone. Concurrent identical questions share a single in-flight
// computation, and the result is kept for a few seconds. Any change to a
// shop's bookings, blocks or staff throws away that shop's entries at once, so
// the shop's own screens and a customer's refresh after a conflict never see a
// stale list. A nil cache computes every time (how tests build the use case).
type availabilityCache struct {
	mu       sync.Mutex
	entries  map[string]*availEntry
	epoch    map[string]uint64 // per shop; bumped on every change
	now      func() time.Time
	computes int64 // for tests: how many real computations ran
}

type availEntry struct {
	done  chan struct{} // closed when the result is ready
	slots []ucinterfaces.AvailabilitySlot
	err   error
	at    time.Time
	shop  string
	epoch uint64
}

func newAvailabilityCache() *availabilityCache {
	return &availabilityCache{entries: map[string]*availEntry{}, epoch: map[string]uint64{}, now: time.Now}
}

func availKey(shopID string, serviceIDs []string, resourceID string, date time.Time) string {
	ids := append([]string(nil), serviceIDs...)
	sort.Strings(ids)
	return shopID + "|" + strings.Join(ids, ",") + "|" + resourceID + "|" + date.UTC().Format("2006-01-02")
}

// get returns the cached/in-flight result for key, or runs compute.
func (c *availabilityCache) get(ctx context.Context, shopID, key string,
	compute func(context.Context) ([]ucinterfaces.AvailabilitySlot, error)) ([]ucinterfaces.AvailabilitySlot, error) {
	if c == nil {
		return compute(ctx)
	}
	c.mu.Lock()
	e, ok := c.entries[key]
	if ok {
		select {
		case <-e.done: // finished: usable while fresh and not invalidated
			if e.err == nil && c.now().Sub(e.at) < availabilityTTL && e.epoch == c.epoch[shopID] {
				c.mu.Unlock()
				return copySlots(e.slots), nil
			}
			ok = false
		default: // still computing: wait for it
		}
	}
	if !ok {
		e = &availEntry{done: make(chan struct{}), shop: shopID, epoch: c.epoch[shopID]}
		c.entries[key] = e
		c.computes++
		c.mu.Unlock()
		// The computation must not die with the first caller's request.
		slots, err := compute(context.WithoutCancel(ctx))
		c.mu.Lock()
		e.slots, e.err, e.at = slots, err, c.now()
		if err != nil && c.entries[key] == e {
			delete(c.entries, key) // never keep a failure
		}
		close(e.done)
		c.sweepLocked()
		c.mu.Unlock()
		return copySlots(slots), err
	}
	c.mu.Unlock()
	select {
	case <-e.done:
		return copySlots(e.slots), e.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// invalidate forgets everything cached for a shop.
func (c *availabilityCache) invalidate(shopID string) {
	if c == nil || shopID == "" {
		return
	}
	c.mu.Lock()
	c.epoch[shopID]++
	c.mu.Unlock()
}

// sweepLocked drops old entries so the map can't grow without bound.
func (c *availabilityCache) sweepLocked() {
	if len(c.entries) < 256 {
		return
	}
	cutoff := c.now().Add(-availabilityTTL)
	for k, e := range c.entries {
		select {
		case <-e.done:
			if e.at.Before(cutoff) {
				delete(c.entries, k)
			}
		default:
		}
	}
}

func copySlots(in []ucinterfaces.AvailabilitySlot) []ucinterfaces.AvailabilitySlot {
	if in == nil {
		return nil
	}
	return append([]ucinterfaces.AvailabilitySlot(nil), in...)
}
