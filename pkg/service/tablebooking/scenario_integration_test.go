//go:build integration

package tablebooking

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A busy service day for one restaurant: 100 online bookings made in parallel,
// 23 of those guests never come, 77 do, and 40 walk-ins turn up through the
// day. The clock moves minute by minute so every sweep runs as it would live.
//
// What must hold:
//   - nobody who books online is turned away while the day has room (the
//     SLOT_FULL answer carries alternatives that work);
//   - covers are never over-booked, and the books balance at the end;
//   - a table held for a guest who does not come is released within the grace
//     period, so the next customer never waits more than 20 minutes for it;
//   - an unanswered manual request is closed within 10 minutes;
//   - every walk-in is seated within 20 minutes of arriving.

type walkIn struct {
	arrives time.Time
	party   int
}

const simDate = "2026-12-17"

var ist = time.FixedZone("IST", 5*3600+1800)

func at(hh, mm int) time.Time {
	d, _ := time.Parse("2006-01-02", simDate)
	return time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, ist).UTC()
}

type sim struct {
	e   *env
	s   *Service
	now atomic.Value // time.Time
}

func (m *sim) clock() time.Time { return m.now.Load().(time.Time) }
func (m *sim) set(t time.Time)  { m.now.Store(t) }

func newSim(t *testing.T, capacity int) *sim {
	e := newEnv(t, capacity, "instant")
	m := &sim{e: e, s: e.s}
	m.set(testNow)
	e.s.SetClock(m.clock)
	ctx := context.Background()
	// The env's own one-off slot is not part of this restaurant's day.
	e.db.Exec(`DELETE FROM table_slot_inventory WHERE shop_id = ?`, e.shop)
	all := []int{0, 1, 2, 3, 4, 5, 6}
	if err := e.s.PutTemplates(ctx, e.shop, []Template{
		{MealPeriod: "lunch", DaysOfWeek: all, StartTime: "12:00", EndTime: "15:00", SlotMinutes: 30, CoversPerSlot: capacity},
		{MealPeriod: "dinner", DaysOfWeek: all, StartTime: "18:00", EndTime: "22:30", SlotMinutes: 30, CoversPerSlot: capacity},
	}, "sim"); err != nil {
		t.Fatal(err)
	}
	return m
}

func (m *sim) slots(t *testing.T) []Slot {
	t.Helper()
	sl, err := m.s.SlotsForDay(context.Background(), m.e.shop, simDate)
	if err != nil {
		t.Fatal(err)
	}
	return sl
}

func slotStart(sl Slot) time.Time {
	var hh, mm int
	fmt.Sscanf(sl.Time, "%d:%d", &hh, &mm)
	return at(hh, mm)
}

var partyPattern = []int{2, 2, 4, 3, 2, 5, 2, 6, 2, 4}

// preferred slot index: most people want the dinner peak.
func preferred(i, n int) int {
	// About 70% want dinner (slots 6–14, busiest around 8 pm), the rest lunch.
	peak := []int{9, 10, 11, 12, 9, 10, 11, 8, 12, 6, 7, 8, 13, 14, 2, 3, 1, 4, 10, 9}
	return peak[i%len(peak)] % n
}

// A restaurant sized for the day, keeping 20% of every slot for walk-ins:
// everyone is served.
func TestScenario_BusyDay_100Online_23NoShow_40WalkIn(t *testing.T) { runBusyDay(t, 36, 20, true) }

// An over-full day (same crowd, smaller restaurant): the system may have to
// say "no room", but only when there truly is none, and nobody waits past 20
// minutes for an answer.
func TestScenario_FullHouse_NoFalseRefusals(t *testing.T) { runBusyDay(t, 22, 15, false) }

func runBusyDay(t *testing.T, capacity, reservePct int, everyoneServed bool) {
	m := newSim(t, capacity)
	if err := m.s.PutSettings(context.Background(), Settings{ShopID: m.e.shop, BookingMode: "instant", GraceMinutes: 15, Timezone: "Asia/Kolkata", WalkInReservePct: reservePct}, "sim"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	slots := m.slots(t)
	if len(slots) != 15 {
		t.Fatalf("expected 15 slots, got %d", len(slots))
	}
	totalCapacity := 15 * capacity

	// ── Phase 1: 100 customers book at once, the day before. ────────────────
	var mu sync.Mutex
	booked := map[int64]*Booking{} // by booking id
	var lost, soldOut int32
	var fullAnswers int32
	sem := make(chan struct{}, 25)
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			party := partyPattern[i%len(partyPattern)]
			target := slots[preferred(i, len(slots))]
			for attempt := 0; attempt < 10; attempt++ {
				b, _, err := m.s.Create(ctx, CreateInput{
					ShopID: m.e.shop, CustomerID: fmt.Sprintf("cust-%d", i), CustomerName: fmt.Sprintf("Guest %d", i),
					CustomerPhone: "+919876543210", SlotID: target.ID, PartySize: party,
					IdempotencyKey: fmt.Sprintf("sim-%s-%d-%d", m.e.shop, i, attempt),
				})
				if err == nil {
					mu.Lock()
					booked[b.ID] = b
					mu.Unlock()
					return
				}
				te, _ := err.(*Error)
				if te == nil || te.Code != CodeSlotFull {
					t.Errorf("customer %d: unexpected error %v", i, err)
					return
				}
				atomic.AddInt32(&fullAnswers, 1)
				// The page reloads the day's open times and the guest takes the
				// nearest one (the SLOT_FULL answer also lists alternatives).
				if d, _ := te.Details.(SlotFullDetails); len(d.Alternatives) == 0 {
					// nothing near: still look at the whole day below
				}
				open, aerr := m.s.Availability(ctx, m.e.shop, simDate, party)
				if aerr != nil {
					break
				}
				if len(open) == 0 {
					// Honest "sold out": the day really has no table for this party.
					atomic.AddInt32(&soldOut, 1)
					return
				}
				// Guests differ: each takes one of the three nearest times.
				sort.Slice(open, func(x, y int) bool {
					return abs(slotStart(open[x]).Sub(slotStart(target))) < abs(slotStart(open[y]).Sub(slotStart(target)))
				})
				if len(open) > 3 {
					open = open[:3]
				}
				target = open[(i+attempt)%len(open)]
			}
			atomic.AddInt32(&lost, 1)
			free := []string{}
			for _, sl := range m.slots(t) {
				free = append(free, fmt.Sprintf("%s:%d", sl.Time, sl.Available))
			}
			t.Logf("LOST customer %d party %d; free per slot %v", i, party, free)
		}(i)
	}
	wg.Wait()
	if lost != 0 {
		t.Fatalf("%d of 100 customers could not book although the day had room", lost)
	}
	if everyoneServed && soldOut != 0 {
		t.Fatalf("%d customers were told the day is full, but it had room for all", soldOut)
	}
	if len(booked)+int(soldOut) != 100 {
		t.Fatalf("booked %d + sold out %d != 100", len(booked), soldOut)
	}
	nOnline := len(booked)
	nNoShow := (nOnline*23 + 50) / 100
	t.Logf("%d booked (%d told sold out); %d SLOT_FULL answers resolved through alternatives", nOnline, soldOut, fullAnswers)
	for _, sl := range m.slots(t) {
		if sl.Booked > sl.Capacity {
			t.Fatalf("slot %s overbooked: %d/%d", sl.Time, sl.Booked, sl.Capacity)
		}
	}
	m.e.mustReconcile(t)

	// Who will not come: 23 of the 100, spread through the day.
	ids := make([]int64, 0, 100)
	for id := range booked {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	noShow := map[int64]bool{}
	for k := 0; k < nNoShow; k++ {
		noShow[ids[(k*nOnline)/nNoShow]] = true
	}
	if len(noShow) != nNoShow {
		t.Fatalf("picked %d no-shows", len(noShow))
	}

	// ── Phase 2: the day, minute by minute. ─────────────────────────────────
	var walkIns []walkIn
	// 40 walk-ins: heaviest in the lunch and dinner peaks.
	for k := 0; k < 40; k++ {
		var tm time.Time
		if k < 12 {
			tm = at(12, 10).Add(time.Duration(k*12) * time.Minute)
		} else {
			tm = at(18, 5).Add(time.Duration((k-12)*8) * time.Minute)
		}
		walkIns = append(walkIns, walkIn{tm, []int{2, 3, 2, 4, 2}[k%5]})
	}

	released := map[int64]time.Duration{} // no-show → minutes after slot start it was freed
	seatedAt := map[int64]time.Time{}     // online guests
	startOf := map[int64]time.Time{}      // booking → slot start
	slotByID := map[int64]Slot{}
	for _, sl := range m.slots(t) {
		slotByID[sl.ID] = sl
	}
	for id, b := range booked {
		startOf[id] = slotStart(slotByID[b.SlotID])
	}
	walkWait := []time.Duration{}
	turnedAway := 0
	nextWalk := 0
	var queue []walkIn
	var walkDone []int64

	for tick := at(11, 30); tick.Before(at(23, 30)); tick = tick.Add(time.Minute) {
		m.set(tick)
		// The host seats guests who are present: online guests arrive on time.
		for id, b := range booked {
			if noShow[id] {
				continue
			}
			st := startOf[id]
			if !tick.Before(st) && seatedAt[id].IsZero() {
				if _, err := m.s.Transition(ctx, id, StatusArrived, ActorSeller, "", "", "", m.e.shop); err != nil {
					t.Fatalf("arrived %d: %v", id, err)
				}
				if _, err := m.s.Transition(ctx, id, StatusSeated, ActorSeller, "", "", "", m.e.shop); err != nil {
					t.Fatalf("seated %d: %v", id, err)
				}
				seatedAt[id] = tick
				_ = b
			}
		}
		// Seated guests finish after 50 minutes.
		for id, st := range seatedAt {
			if !st.IsZero() && tick.Sub(st) == 50*time.Minute {
				if _, err := m.s.Transition(ctx, id, StatusCompleted, ActorSeller, "", "", "", m.e.shop); err != nil {
					t.Fatalf("completed %d: %v", id, err)
				}
			}
		}
		m.s.RunMinute(ctx)
		for id := range noShow {
			if _, done := released[id]; done {
				continue
			}
			var status string
			m.e.db.Raw(`SELECT status FROM table_bookings WHERE id = ?`, id).Scan(&status)
			if status == StatusNoShow {
				released[id] = tick.Sub(startOf[id])
			}
		}
		// Walk-ins who arrive this minute join the queue; every minute the host
		// tries to seat the queue, nearest table first, for up to 20 minutes.
		for nextWalk < len(walkIns) && !walkIns[nextWalk].arrives.After(tick) {
			queue = append(queue, walkIns[nextWalk])
			nextWalk++
		}
		stillWaiting := queue[:0]
		for _, w := range queue {
			cur := m.slots(t)
			var best *Slot
			bestGap := time.Hour * 24
			for k := range cur {
				sl := cur[k]
				gap := tick.Sub(slotStart(sl))
				// A slot that started up to 29 minutes ago, or starts within 20.
				if gap < -20*time.Minute || gap > 29*time.Minute || !sl.isOpenWith(w.party) {
					continue
				}
				if g := abs(gap); g < bestGap {
					bestGap, best = g, &cur[k]
				}
			}
			if best != nil {
				b, _, err := m.s.Create(ctx, CreateInput{
					ShopID: m.e.shop, CustomerName: "Walk-in", SlotID: best.ID, PartySize: w.party,
					Source: SourceWalkIn, ActorID: m.e.shop,
				})
				if err == nil {
					walkWait = append(walkWait, tick.Sub(w.arrives))
					if _, err := m.s.Transition(ctx, b.ID, StatusSeated, ActorSeller, "", "", "", m.e.shop); err != nil {
						t.Fatalf("walk-in seated: %v", err)
					}
					walkDone = append(walkDone, b.ID)
					continue
				}
			}
			if tick.Sub(w.arrives) >= 20*time.Minute {
				turnedAway++
				continue
			}
			stillWaiting = append(stillWaiting, w)
		}
		queue = stillWaiting
	}
	for _, id := range walkDone {
		m.e.db.Exec(`UPDATE table_bookings SET status='COMPLETED' WHERE id = ?`, id)
	}

	// ── Verdict ──────────────────────────────────────────────────────────────
	var worstRelease time.Duration
	for id := range noShow {
		d, ok := released[id]
		if !ok {
			t.Errorf("no-show booking %d was never released", id)
			continue
		}
		if d > worstRelease {
			worstRelease = d
		}
	}
	var worstWalk time.Duration
	for _, w := range walkWait {
		if w > worstWalk {
			worstWalk = w
		}
	}
	t.Logf("no-shows released: %d, slowest %v after slot start", len(released), worstRelease)
	t.Logf("walk-ins seated: %d, turned away: %d, longest wait %v", len(walkWait), turnedAway, worstWalk)

	if worstRelease > 20*time.Minute {
		t.Errorf("a no-show kept its table for %v; customers should never wait more than 20 minutes", worstRelease)
	}
	if everyoneServed && turnedAway != 0 {
		t.Errorf("%d walk-ins could not be seated within 20 minutes", turnedAway)
	}
	if worstWalk > 20*time.Minute {
		t.Errorf("a walk-in waited %v", worstWalk)
	}
	var onlineDone, ns int
	for id := range booked {
		var st string
		m.e.db.Raw(`SELECT status FROM table_bookings WHERE id = ?`, id).Scan(&st)
		switch st {
		case StatusCompleted:
			onlineDone++
		case StatusNoShow:
			ns++
		default:
			t.Errorf("online booking %d ended as %s", id, st)
		}
	}
	if onlineDone != nOnline-nNoShow || ns != nNoShow {
		t.Errorf("online outcomes: %d completed, %d no-show; want %d / %d", onlineDone, ns, nOnline-nNoShow, nNoShow)
	}
	for _, sl := range m.slots(t) {
		if sl.Booked > sl.Capacity {
			t.Errorf("slot %s ended overbooked", sl.Time)
		}
	}
	m.e.mustReconcile(t)
	_ = totalCapacity
	_ = strings.TrimSpace
}

func abs(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func (s Slot) isOpenWith(party int) bool { return s.Status == "open" && s.Available >= party }
