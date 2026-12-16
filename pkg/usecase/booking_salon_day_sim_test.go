package usecase

// A one-day simulation of a busy salon: 4 staff, 50 online bookings (half made
// at the same moment for the same popular times, half spread out) and 50
// walk-ins arriving through the day. It drives the real use case (availability,
// booking, check-in, start, done, no-show) over an in-memory repo that enforces
// the same no-overlap rule as the database, and reports what happened.
//
// Run:  go test ./pkg/usecase -run TestSalonDay -v

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

type simRepo struct{ *rulesRepo }

func (r simRepo) UpdateBookingResource(_ context.Context, id, resourceID string, _ *domain.BookingEvent) error {
	var target *domain.Booking
	for _, b := range r.bookings {
		if b.ID == id {
			target = b
		}
	}
	if target == nil {
		return errors.New("not found")
	}
	if target.StartAt != nil && target.EndAt != nil {
		for _, o := range r.bookings {
			if o.ID == id || !r.holds(o) || o.StartAt == nil || o.ResourceID == nil || *o.ResourceID != resourceID {
				continue
			}
			if target.StartAt.Before(*o.EndAt) && o.StartAt.Before(*target.EndAt) {
				return repointerfaces.ErrBookingOverlap{}
			}
		}
	}
	rid := resourceID
	target.ResourceID = &rid
	return nil
}

type simServices struct{ *rulesServices }

// The learned-duration stats are not what this simulation is about.
func (s simServices) UpsertDurationStat(context.Context, *domain.DurationStat) error { return nil }

type simCust struct {
	id       int
	phone    string
	svc      string
	booking  *domain.Booking
	arrives  time.Time // when they show up (zero = never)
	noShow   bool
	walkIn   bool
	arrived  bool
	arriveAt time.Time
	started  time.Time
	ended    time.Time
	service  time.Duration // real time the service takes
}

func simDay(t *testing.T, smart bool, walkIns int) {
	rng := rand.New(rand.NewSource(7))
	ctx := context.Background()
	staff := []string{"ravi", "amit", "pooja", "neha"}
	svcs := []domain.BookingService{svcDef("haircut", 30), svcDef("beard", 20), svcDef("facial", 45), svcDef("colour", 90)}
	var res []domain.BookingResource
	for _, s := range staff {
		res = append(res, staffDef(s))
	}
	shop := newRulesShop(svcs, res...)
	shop.cfg = svcbooking.Resolve(nil) // the platform defaults, as a new shop gets
	shop.cfg["booking.enabled"] = true // the seller switched online booking on
	shop.cfg["availability.defaultOpen"] = "09:00"
	shop.cfg["availability.defaultClose"] = "21:00"
	shop.uc.bookings = simRepo{shop.repo}
	shop.uc.services = simServices{shop.svc}
	weights := []struct {
		id string
		w  int
	}{{"haircut", 40}, {"beard", 20}, {"facial", 25}, {"colour", 15}}
	pick := func() string {
		n := rng.Intn(100)
		for _, w := range weights {
			if n < w.w {
				return w.id
			}
			n -= w.w
		}
		return "haircut"
	}
	menu := map[string]int{"haircut": 30, "beard": 20, "facial": 45, "colour": 90}

	// ── Phase 1: 50 online bookings, the evening before ────────────────────
	shop.uc.clock = svcbooking.FixedClock{T: time.Date(2030, 6, 3, 20, 0, 0, 0, ist)}
	var custs []*simCust
	okCount, taken, other := 0, 0, 0
	withAlt := 0
	var otherErrs = map[string]int{}
	noSlots := map[string]int{}
	hot := []time.Time{at(10, 0), at(11, 0), at(17, 0), at(18, 0), at(19, 0)}
	for i := 0; i < 50; i++ {
		c := &simCust{id: i, phone: fmt.Sprintf("+9198%08d", i), svc: pick()}
		var want time.Time
		if i < 25 {
			// Everyone sees the same list at the same moment and goes for a
			// popular time: five people per popular time, four staff.
			want = hot[i%len(hot)]
		} else {
			list, err := shop.uc.AvailableSlots(ctx, "shop_1", []string{c.svc}, "", testDay)
			if err != nil {
				t.Fatalf("slots: %v", err)
			}
			if len(list) == 0 {
				// nothing to pick: this customer leaves without booking
				noSlots[c.svc]++
				continue
			}
			want = list[rng.Intn(len(list))].Start
		}
		b, err := shop.uc.CreateBooking(ctx, ucinterfaces.CreateBookingInput{
			ShopID: "shop_1", ServiceIDs: []string{c.svc}, Start: want,
			CustomerName: fmt.Sprintf("Cust%02d", i), CustomerPhone: c.phone, Source: domain.BookingSourceWeb,
		})
		switch {
		case err == nil:
			okCount++
			c.booking = b
			custs = append(custs, c)
		case errors.Is(err, ErrSlotTaken):
			taken++
			var st *SlotTakenError
			if errors.As(err, &st) && len(st.Alternatives) > 0 {
				withAlt++
			}
			// the customer retries at the first alternative offered, else gives up
			if alts := alternativesOf(err); len(alts) > 0 {
				if b2, err2 := shop.uc.CreateBooking(ctx, ucinterfaces.CreateBookingInput{
					ShopID: "shop_1", ServiceIDs: []string{c.svc}, Start: alts[0],
					CustomerName: fmt.Sprintf("Cust%02d", i), CustomerPhone: c.phone, Source: domain.BookingSourceWeb,
				}); err2 == nil {
					c.booking = b2
					custs = append(custs, c)
				}
			}
		default:
			other++
			otherErrs[err.Error()]++
		}
	}
	booked := len(custs)
	t.Logf("customers who saw NO times at all for their service (lost): %v", noSlots)
	t.Logf("ONLINE: %d tried | %d booked first time | %d told 'slot just taken' (%d of those got alternatives) | %d other errors %v | %d ended up booked after retry",
		50, okCount, taken, withAlt, other, otherErrs, booked)

	// double-booking check on the booked intervals
	if n := overlapsPerStaff(shop.repo.bookings); n > 0 {
		t.Errorf("DOUBLE BOOKING: %d overlapping bookings on one staff member", n)
	}
	// load per hour
	perHour := map[int]int{}
	for _, c := range custs {
		perHour[c.booking.StartAt.In(ist).Hour()]++
	}
	t.Logf("booked starts per hour: %v", perHour)

	// arrival behaviour of booked customers
	for _, c := range custs {
		switch r := rng.Intn(100); {
		case r < 10:
			c.noShow = true
		case r < 30:
			c.arrives = c.booking.StartAt.Add(time.Duration(5+rng.Intn(11)) * time.Minute)
		default:
			c.arrives = c.booking.StartAt.Add(-time.Duration(rng.Intn(4)) * time.Minute)
		}
	}

	// 50 walk-ins at random times, heavier in the afternoon and evening
	for i := 0; i < walkIns; i++ {
		var h int
		if rng.Intn(100) < 65 {
			h = 14 + rng.Intn(7) // 14:00-20:59
		} else {
			h = 9 + rng.Intn(5)
		}
		a := at(h, rng.Intn(60))
		svc := pick()
		c := &simCust{id: 100 + i, phone: "", svc: svc, walkIn: true, arrives: a}
		custs = append(custs, c)
	}

	// ── Phase 2: the day, minute by minute ─────────────────────────────────
	jitter := func(d int) time.Duration { return time.Duration(float64(d)*(0.85+rng.Float64()*0.4)) * time.Minute }
	for _, c := range custs {
		c.service = jitter(menu[c.svc])
	}
	var serving = map[string]*simCust{} // staff -> who is in the chair
	var queue []*simCust                // arrived, waiting, in arrival order
	maxQueue, startErrs, reassigns, noShows := 0, 0, 0, 0
	startErrKinds := map[string]int{}
	byBooking := map[string]*simCust{}
	for _, c := range custs {
		if c.booking != nil {
			byBooking[c.booking.ID] = c
		}
	}
	start := at(8, 55)
	end := at(23, 30)
	for now := start; now.Before(end); now = now.Add(time.Minute) {
		shop.uc.clock = svcbooking.FixedClock{T: now}
		// arrivals
		for _, c := range custs {
			if c.arrived || c.noShow || c.arrives.IsZero() || c.arrives.After(now) {
				continue
			}
			c.arrived, c.arriveAt = true, now
			if c.walkIn {
				var ids []string
				ids = []string{c.svc}
				b, err := shop.uc.StartWalkIn(ctx, ucinterfaces.StartWalkInInput{ShopID: "shop_1", ServiceIDs: ids, Name: "Walk-in", Queue: true})
				if err != nil {
					t.Fatalf("walk-in: %v", err)
				}
				c.booking = b
				byBooking[b.ID] = c
			} else if _, err := shop.uc.Transition(ctx, c.booking.ID, "shop_1", domain.BookingCheckedIn, domain.ActorSeller, "checkin", ""); err != nil {
				t.Fatalf("check-in: %v", err)
			}
			queue = append(queue, c)
		}
		// completions
		for s, c := range serving {
			if !c.started.Add(c.service).After(now) {
				if _, err := shop.uc.Transition(ctx, c.booking.ID, "shop_1", domain.BookingCompleted, domain.ActorSeller, "done", ""); err != nil {
					t.Fatalf("done: %v", err)
				}
				c.ended = now
				delete(serving, s)
			}
		}
		// the seller marks booked customers who never came as no-shows after 20 min
		for _, c := range custs {
			if c.noShow && !c.walkIn && c.booking.Status != domain.BookingNoShow && now.After(c.booking.StartAt.Add(20*time.Minute)) {
				if _, err := shop.uc.Transition(ctx, c.booking.ID, "shop_1", domain.BookingNoShow, domain.ActorSeller, "no-show", ""); err == nil {
					c.booking.Status = domain.BookingNoShow
					noShows++
				}
			}
		}
		// the seller fills every free chair
		for _, s := range staff {
			if serving[s] != nil {
				continue
			}
			var next *simCust
			// 1. someone booked with this staff member who is waiting and due
			for _, c := range queue {
				if c.walkIn || *byBooking[c.booking.ID].booking.ResourceID != s {
					continue
				}
				if next == nil || c.booking.StartAt.Before(*next.booking.StartAt) {
					next = c
				}
			}
			// 2. else the longest-waiting arrived person (booked with someone
			//    busy, or a walk-in)
			if next == nil {
				for _, c := range queue {
					if smart && c.walkIn {
						// only if it finishes before this staff member's next booking
						if nb := nextBookedStart(shop.repo.bookings, s, now); nb != nil && now.Add(c.service+5*time.Minute).After(*nb) {
							continue
						}
					}
					next = c
					break
				}
			}
			if next == nil {
				continue
			}
			if next.booking.ResourceID == nil || *next.booking.ResourceID != s {
				if _, err := shop.uc.AssignResource(ctx, "shop_1", next.booking.ID, s); err != nil {
					startErrs++
					continue
				}
				reassigns++
			}
			if _, err := shop.uc.Transition(ctx, next.booking.ID, "shop_1", domain.BookingInService, domain.ActorSeller, "start", ""); err != nil {
				startErrs++
				startErrKinds[err.Error()]++
				continue
			}
			next.started = now
			serving[s] = next
			for i, c := range queue {
				if c == next {
					queue = append(queue[:i], queue[i+1:]...)
					break
				}
			}
		}
		if len(queue) > maxQueue {
			maxQueue = len(queue)
		}
	}

	// ── Report ─────────────────────────────────────────────────────────────
	var bookedWaits, walkWaits []float64
	served, unserved := 0, 0
	lateBooked := 0
	for _, c := range custs {
		if c.noShow {
			continue
		}
		if c.started.IsZero() {
			unserved++
			continue
		}
		served++
		if c.walkIn {
			walkWaits = append(walkWaits, c.started.Sub(c.arriveAt).Minutes())
		} else {
			w := c.started.Sub(*c.booking.StartAt).Minutes()
			if w < 0 {
				w = 0
			}
			bookedWaits = append(bookedWaits, w)
			if w > 10 {
				lateBooked++
			}
		}
	}
	pol := "NAIVE seller (starts a walk-in whenever a chair is free)"
	if smart {
		pol = "CAREFUL seller (starts a walk-in only if it ends before that staff member's next booking)"
	}
	t.Logf("── DAY RESULT · %s", pol)
	t.Logf("served %d | not served by close %d | no-shows %d | max people waiting at once %d | chair swaps %d | swaps refused or failed starts %d",
		served, unserved, noShows, maxQueue, reassigns, startErrs)
	t.Logf("start errors by kind: %v", startErrKinds)
	t.Logf("BOOKED customers' wait past their booked time: %s; %d of %d waited more than 10 min", stats(bookedWaits), lateBooked, len(bookedWaits))
	t.Logf("WALK-INS' wait after arriving:                 %s", stats(walkWaits))
	if n := doubleServed(custs); n > 0 {
		t.Errorf("a staff member was serving two customers at once %d times", n)
	}
	var lastEnd time.Time
	for _, c := range custs {
		if c.ended.After(lastEnd) {
			lastEnd = c.ended
		}
	}
	t.Logf("last customer finished at %s", lastEnd.In(ist).Format("15:04"))
}

func TestSalonDay_NaiveSeller(t *testing.T)   { simDay(t, false, 50) }
func TestSalonDay_CarefulSeller(t *testing.T) { simDay(t, true, 50) }

// Bookings alone, no walk-ins: shows whether booked customers are served on time
// when nothing else competes for the chairs.
func TestSalonDay_OnlineOnly(t *testing.T) { simDay(t, false, 0) }

// A staff member serves one person at a time: starting a second service while
// the first is still running is refused, and works again once it is done.
func TestSalonDay_StartWhileStaffBusyIsRefused(t *testing.T) {
	shop := newRulesShop([]domain.BookingService{svcDef("haircut", 30)}, staffDef("ravi"))
	shop.cfg = svcbooking.Resolve(nil)
	shop.cfg["booking.enabled"] = true
	shop.cfg["availability.defaultOpen"] = "09:00"
	shop.uc.clock = svcbooking.FixedClock{T: time.Date(2030, 6, 3, 20, 0, 0, 0, ist)}
	ctx := context.Background()
	a, errA := shop.uc.CreateBooking(ctx, ucinterfaces.CreateBookingInput{ShopID: "shop_1", ServiceIDs: []string{"haircut"}, Start: at(10, 0), CustomerName: "A", CustomerPhone: "+911", Source: domain.BookingSourceWeb})
	b, errB := shop.uc.CreateBooking(ctx, ucinterfaces.CreateBookingInput{ShopID: "shop_1", ServiceIDs: []string{"haircut"}, Start: at(11, 0), CustomerName: "B", CustomerPhone: "+912", Source: domain.BookingSourceWeb})
	if errA != nil || errB != nil {
		t.Fatalf("setup: %v %v", errA, errB)
	}
	shop.uc.clock = svcbooking.FixedClock{T: at(10, 5)}
	for _, id := range []string{a.ID, b.ID} {
		if _, err := shop.uc.Transition(ctx, id, "shop_1", domain.BookingCheckedIn, domain.ActorSeller, "checkin", ""); err != nil {
			t.Fatalf("check-in: %v", err)
		}
	}
	if _, err := shop.uc.Transition(ctx, a.ID, "shop_1", domain.BookingInService, domain.ActorSeller, "start", ""); err != nil {
		t.Fatalf("first start: %v", err)
	}
	if _, err := shop.uc.Transition(ctx, b.ID, "shop_1", domain.BookingInService, domain.ActorSeller, "start", ""); !errors.Is(err, ErrStaffBusy) {
		t.Fatalf("second start while the staff member is busy: want ErrStaffBusy, got %v", err)
	}
	if _, err := shop.uc.Transition(ctx, a.ID, "shop_1", domain.BookingCompleted, domain.ActorSeller, "done", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.uc.Transition(ctx, b.ID, "shop_1", domain.BookingInService, domain.ActorSeller, "start", ""); err != nil {
		t.Fatalf("start after the first is done: %v", err)
	}
}

// ── Customers who book and never come ──────────────────────────────────────

// Four customers book 10:00 facials, one per staff member; Ravi's customer
// never comes. Until the owner marks the no-show, Ravi's time stays held and
// customers browsing at 10:20 can't book it. The owner is nudged once, and the
// moment they mark the no-show the time is on sale again.
func TestSalonDay_NoShowFreesTheTimeForOtherCustomers(t *testing.T) {
	staff := []string{"ravi", "amit", "pooja", "neha"}
	var res []domain.BookingResource
	for _, s := range staff {
		res = append(res, staffDef(s))
	}
	s, r := p3Shop([]domain.BookingService{svcDef("facial", 45)}, res...)
	s.cfg = svcbooking.Resolve(nil)
	for k, v := range map[string]any{"booking.enabled": true, "availability.defaultOpen": "09:00", "booking.minLeadMin": 15} {
		s.cfg[k] = v
	}
	ctx := context.Background()
	s.at(time.Date(2030, 6, 3, 20, 0, 0, 0, ist))
	ids := map[string]string{}
	for i, st := range staff {
		b, err := s.book(at(10, 0), fmt.Sprintf("+9190000000%d", i), "", "facial", st)
		if err != nil {
			t.Fatalf("book %s: %v", st, err)
		}
		ids[st] = b.ID
	}
	// The three who came are checked in and started at 10:00; Ravi's never shows.
	s.at(at(10, 0))
	for _, st := range staff[1:] {
		for _, to := range []domain.BookingStatus{domain.BookingCheckedIn, domain.BookingInService} {
			if _, err := s.uc.Transition(ctx, ids[st], "shop_1", to, domain.ActorSeller, "x", ""); err != nil {
				t.Fatalf("%s %s: %v", st, to, err)
			}
		}
	}
	firstFor := func(staff string) string {
		out, err := s.uc.AvailableSlots(ctx, "shop_1", []string{"facial"}, staff, testDay)
		if err != nil || len(out) == 0 {
			return "none"
		}
		return out[0].Start.In(ist).Format("15:04")
	}
	// 10:20 — the automation is OFF for this shop; the nudge still goes out.
	s.cfg["arrival.automationEnabled"] = false
	sweep(t, s, tuesday(10, 20))
	if eventTypes(r.rulesRepo)["ARRIVAL_PROMPT"] != 1 {
		t.Fatalf("the owner should be nudged once about Ravi's missing customer, got %v", eventTypes(r.rulesRepo))
	}
	sweep(t, s, tuesday(10, 25)) // and not again
	if eventTypes(r.rulesRepo)["ARRIVAL_PROMPT"] != 1 {
		t.Fatalf("the nudge must be sent once, got %d", eventTypes(r.rulesRepo)["ARRIVAL_PROMPT"])
	}
	held := firstFor("ravi")
	// 10:21 — the owner marks the no-show.
	s.at(tuesday(10, 21))
	if _, err := s.uc.Transition(ctx, ids["ravi"], "shop_1", domain.BookingNoShow, domain.ActorSeller, "no-show", ""); err != nil {
		t.Fatal(err)
	}
	freed := firstFor("ravi")
	t.Logf("Ravi's first bookable time at 10:21: %s while the no-show was unmarked, %s once marked", held, freed)
	if held == freed {
		t.Fatalf("marking the no-show must put Ravi's time back on sale (%s vs %s)", held, freed)
	}
	// and a customer can actually take it
	st, _ := time.ParseInLocation("15:04", freed, ist)
	want := time.Date(2030, 6, 4, st.Hour(), st.Minute(), 0, 0, ist).UTC()
	if _, err := s.book(want, "+919111111111", "", "facial", "ravi"); err != nil {
		t.Fatalf("a new customer could not book the freed time %s: %v", freed, err)
	}
}

func alternativesOf(err error) []time.Time {
	var st *SlotTakenError
	var out []time.Time
	if errors.As(err, &st) {
		for _, a := range st.Alternatives {
			out = append(out, a.Start)
		}
	}
	return out
}

func nextBookedStart(bs []*domain.Booking, staff string, now time.Time) *time.Time {
	var best *time.Time
	for _, b := range bs {
		if b.ResourceID == nil || *b.ResourceID != staff || b.StartAt == nil || !svcbooking.HoldsSlot(b.Status) || b.Status == domain.BookingInService {
			continue
		}
		if b.StartAt.After(now) && (best == nil || b.StartAt.Before(*best)) {
			best = b.StartAt
		}
	}
	return best
}

func overlapsPerStaff(bs []*domain.Booking) int {
	n := 0
	for i, a := range bs {
		for _, b := range bs[i+1:] {
			if a.ResourceID == nil || b.ResourceID == nil || *a.ResourceID != *b.ResourceID || a.StartAt == nil || b.StartAt == nil {
				continue
			}
			if !svcbooking.HoldsSlot(a.Status) || !svcbooking.HoldsSlot(b.Status) {
				continue
			}
			if a.StartAt.Before(*b.EndAt) && b.StartAt.Before(*a.EndAt) {
				n++
			}
		}
	}
	return n
}

func doubleServed(cs []*simCust) int {
	n := 0
	for i, a := range cs {
		for _, b := range cs[i+1:] {
			if a.started.IsZero() || b.started.IsZero() || a.booking == nil || b.booking == nil ||
				a.booking.ResourceID == nil || b.booking.ResourceID == nil || *a.booking.ResourceID != *b.booking.ResourceID {
				continue
			}
			if a.started.Before(b.ended) && b.started.Before(a.ended) {
				n++
			}
		}
	}
	return n
}

func stats(v []float64) string {
	if len(v) == 0 {
		return "none"
	}
	sort.Float64s(v)
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	p := func(q float64) float64 { return v[int(q*float64(len(v)-1))] }
	return fmt.Sprintf("avg %.0f min, median %.0f, p90 %.0f, worst %.0f (n=%d)", sum/float64(len(v)), p(0.5), p(0.9), v[len(v)-1], len(v))
}
