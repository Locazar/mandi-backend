package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

func (r *phase2Repo) ListOpenPastStart(_ context.Context, now, since time.Time, limit int) ([]domain.Booking, error) {
	var out []domain.Booking
	for _, b := range r.bookings {
		switch b.Status {
		case domain.BookingConfirmed, domain.BookingCheckedIn, domain.BookingInService:
		default:
			continue
		}
		if b.StartAt != nil && !b.StartAt.After(now) && !b.StartAt.Before(since) {
			out = append(out, *b)
		}
	}
	return out, nil
}

// p3Shop is a shop with arrival automation on and the doc's defaults.
func p3Shop(svcs []domain.BookingService, res ...domain.BookingResource) (*rulesShop, *phase2Repo) {
	s, r := p2Shop(svcs, res...)
	for k, v := range map[string]any{
		"arrival.automationEnabled": true, "late.graceMin": 10, "late.limitMin": 15, "late.action": "ASK",
		"late.waitMoreMin": 10, "noshow.autoAfterHours": 2, "noshow.undoWindowMin": 120,
		"noshow.completeWindowHours": 24, "service.autoCompleteAfterMin": 30, "overrun.notifyAfterMin": 10,
		"eta.notifyOnChangeMin": 3, "booking.minLeadMin": 0,
	} {
		s.cfg[k] = v
	}
	return s, r
}

// booked makes a 30-minute booking at 16:30 IST on the test day (made the day before).
func booked(t *testing.T, s *rulesShop, h, m int, phone string) *domain.Booking {
	t.Helper()
	s.at(time.Date(2030, 6, 3, 10, 0, 0, 0, ist))
	b, err := s.book(at(h, m), phone, "", "cut", "ravi")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func tuesday(h, m int) time.Time { return time.Date(2030, 6, 4, h, m, 0, 0, ist) }

func checkIn(t *testing.T, s *rulesShop, id string) *domain.Booking {
	t.Helper()
	b, err := s.uc.Transition(context.Background(), id, "shop_1", domain.BookingCheckedIn, domain.ActorSeller, "checkin", "")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func stored(r *phase2Repo, id string) *domain.Booking {
	b, _ := r.GetBookingByID(context.Background(), id)
	return b
}

// ── Arrival: early, on time, late ───────────────────────────────────────────

func TestArrival_EarlyCheckInRecordsNoLateness(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 20))
	got := checkIn(t, s, b.ID)
	if got.Status != domain.BookingCheckedIn || got.LateMinutes != 0 || got.CheckInAt == nil {
		t.Errorf("%s late=%d", got.Status, got.LateMinutes)
	}
}

func TestArrival_EarlyStartMovesBookingEarlierAndFreesTheEnd(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 15))
	checkIn(t, s, b.ID)
	got, err := s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingInService, domain.ActorSeller, "start", "")
	if err != nil {
		t.Fatal(err)
	}
	if !got.StartAt.Equal(tuesday(16, 15)) || !got.EndAt.Equal(tuesday(16, 45)) {
		t.Errorf("window = %v - %v, want 16:15 - 16:45", got.StartAt, got.EndAt)
	}
	// The freed 16:45-17:00 is bookable.
	if _, err := s.book(at(16, 45), "+912", "", "cut", "ravi"); err != nil {
		t.Errorf("freed time should be open: %v", err)
	}
	if eventTypes(r.rulesRepo)["STARTED_EARLY"] != 1 {
		t.Error("no STARTED_EARLY event")
	}
}

func TestArrival_EarlyStartBlockedByPreviousBookingStillStarts(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.book(at(16, 0), "+910", "", "cut", "ravi") // 16:00-16:30
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 10))
	checkIn(t, s, b.ID)
	got, err := s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingInService, domain.ActorSeller, "start", "")
	if err != nil || got.Status != domain.BookingInService {
		t.Fatalf("start must still work: %v %v", got, err)
	}
	if !got.StartAt.Equal(tuesday(16, 30)) {
		t.Errorf("start moved to %v although the provider is busy until 16:30", got.StartAt)
	}
}

func TestArrival_WithinGraceIsRecordedButChangesNothing(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 38))
	got := checkIn(t, s, b.ID)
	if got.LateMinutes != 8 || !got.EndAt.Equal(tuesday(17, 0)) || got.PlannedDurationMin != 30 {
		t.Errorf("late=%d end=%v planned=%d", got.LateMinutes, got.EndAt, got.PlannedDurationMin)
	}
	opts, _ := s.uc.LateOptions(context.Background(), b.ID, "shop_1")
	if opts.NeedsDecision {
		t.Error("within grace no decision is needed")
	}
	if _, err := s.uc.ApplyLateAction(context.Background(), b.ID, "shop_1", LateShorten); !errors.Is(err, ErrNotLate) {
		t.Errorf("err = %v, want not late", err)
	}
	_ = r
}

func TestArrival_PastGraceAsksTheOwnerByDefault(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.book(at(18, 0), "+910", "", "cut", "ravi") // next booking, plenty of room
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 42))
	got := checkIn(t, s, b.ID)
	if got.LateMinutes != 12 || got.PlannedDurationMin != 30 || !got.EndAt.Equal(tuesday(17, 0)) {
		t.Errorf("ask mode must not change the booking: late=%d planned=%d end=%v", got.LateMinutes, got.PlannedDurationMin, got.EndAt)
	}
	o, err := s.uc.LateOptions(context.Background(), b.ID, "shop_1")
	if err != nil || !o.NeedsDecision || o.Default != "ASK" {
		t.Fatalf("%+v %v", o, err)
	}
	if o.ShortenedMinutes != 18 || !o.NextSlotFree || o.NextFreeStart == nil {
		t.Errorf("options = %+v", o)
	}
}

func TestArrival_LateOptionsReportBusyNextSlot(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.book(at(17, 0), "+910", "", "cut", "ravi") // starts right when this one ends
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 42))
	checkIn(t, s, b.ID)
	o, _ := s.uc.LateOptions(context.Background(), b.ID, "shop_1")
	if o.NextSlotFree {
		t.Error("serving in full would run into the 17:00 booking")
	}
}

func TestLate_ShortenFitsTheSlot(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 42))
	checkIn(t, s, b.ID)
	got, err := s.uc.ApplyLateAction(context.Background(), b.ID, "shop_1", LateShorten)
	if err != nil {
		t.Fatal(err)
	}
	if got.PlannedDurationMin != 18 || !got.EndAt.Equal(tuesday(17, 0)) {
		t.Errorf("planned=%d end=%v, want 18 min ending 17:00", got.PlannedDurationMin, got.EndAt)
	}
	if eventTypes(r.rulesRepo)["LATE_SHORTENED"] != 1 {
		t.Error("no audit event")
	}
}

func TestLate_ServeInFullWhenNextSlotFree(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.book(at(18, 0), "+910", "", "cut", "ravi")
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 42))
	checkIn(t, s, b.ID)
	got, err := s.uc.ApplyLateAction(context.Background(), b.ID, "shop_1", LateFull)
	if err != nil {
		t.Fatal(err)
	}
	if !got.EndAt.Equal(tuesday(17, 12)) || got.PlannedDurationMin != 30 {
		t.Errorf("end=%v planned=%d, want 17:12 and 30", got.EndAt, got.PlannedDurationMin)
	}
}

func TestLate_ServeInFullRefusedWhenNextBookingIsTooClose(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.book(at(17, 0), "+910", "", "cut", "ravi")
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 42))
	checkIn(t, s, b.ID)
	_, err := s.uc.ApplyLateAction(context.Background(), b.ID, "shop_1", LateFull)
	if !errors.Is(err, ErrNextSlotBusy) {
		t.Fatalf("err = %v", err)
	}
	if !stored(r, b.ID).EndAt.Equal(tuesday(17, 0)) {
		t.Error("a refused action must change nothing")
	}
}

func TestLate_MoveToNextFreeSlot(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.book(at(17, 0), "+910", "", "cut", "ravi") // 17:00-17:30 taken
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 42))
	checkIn(t, s, b.ID)
	got, err := s.uc.ApplyLateAction(context.Background(), b.ID, "shop_1", LateNextSlot)
	if err != nil {
		t.Fatal(err)
	}
	if !got.StartAt.Equal(tuesday(17, 30)) || got.Status != domain.BookingCheckedIn {
		t.Errorf("start=%v status=%s, want 17:30 and still checked in", got.StartAt, got.Status)
	}
	_ = r
}

func TestLate_NoFreeSlotLeftToday(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 20, 30, "+911") // closes 21:00
	s.at(tuesday(20, 45))
	checkIn(t, s, b.ID)
	if _, err := s.uc.ApplyLateAction(context.Background(), b.ID, "shop_1", LateNextSlot); !errors.Is(err, ErrNoNextSlot) {
		t.Errorf("err = %v, want no next slot", err)
	}
}

func TestLate_ShopSettingShortensAutomatically(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["late.action"] = "SHORTEN"
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 42))
	got := checkIn(t, s, b.ID)
	if got.PlannedDurationMin != 18 {
		t.Errorf("planned = %d, want 18", got.PlannedDurationMin)
	}
}

func TestLate_ShopSettingServesInFullWhenPossible(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["late.action"] = "FULL"
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 42))
	got := checkIn(t, s, b.ID)
	if !got.EndAt.Equal(tuesday(17, 12)) {
		t.Errorf("end = %v, want 17:12", got.EndAt)
	}
	// Next slot busy: the check-in still works and the booking is left alone.
	s2, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s2.cfg["late.action"] = "FULL"
	s2.book(at(17, 0), "+910", "", "cut", "ravi")
	b2 := booked(t, s2, 16, 30, "+911")
	s2.at(tuesday(16, 42))
	got2 := checkIn(t, s2, b2.ID)
	if got2.Status != domain.BookingCheckedIn || !got2.EndAt.Equal(tuesday(17, 0)) {
		t.Errorf("%s end=%v", got2.Status, got2.EndAt)
	}
}

func TestLate_OnlyForThisShopsCheckedInBookings(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	if _, err := s.uc.ApplyLateAction(context.Background(), b.ID, "shop_1", LateShorten); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("not checked in err = %v", err)
	}
	if _, err := s.uc.LateOptions(context.Background(), b.ID, "other"); !errors.Is(err, ErrBookingForbidden) {
		t.Errorf("other shop err = %v", err)
	}
}

// ── Not arriving ────────────────────────────────────────────────────────────

func sweep(t *testing.T, s *rulesShop, now time.Time) {
	t.Helper()
	s.at(now)
	if _, err := s.uc.SweepArrivals(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestNoShow_PromptAtLateLimitOnceOnly(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	sweep(t, s, tuesday(16, 44)) // 14 min: not yet
	if eventTypes(r.rulesRepo)["ARRIVAL_PROMPT"] != 0 {
		t.Fatal("prompted before the late limit")
	}
	sweep(t, s, tuesday(16, 46)) // 16 min
	sweep(t, s, tuesday(16, 50)) // sweep again
	if got := eventTypes(r.rulesRepo)["ARRIVAL_PROMPT"]; got != 1 {
		t.Errorf("prompts = %d, want exactly 1", got)
	}
	if stored(r, b.ID).Status != domain.BookingConfirmed {
		t.Error("a prompt must not change the status")
	}
}

func TestNoShow_WaitMoreHoldsOffThenPromptsAgain(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	sweep(t, s, tuesday(16, 46))
	s.at(tuesday(16, 47))
	if _, err := s.uc.WaitMore(context.Background(), b.ID, "shop_1"); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, tuesday(16, 55)) // inside the 10 minutes
	if got := eventTypes(r.rulesRepo)["ARRIVAL_PROMPT"]; got != 1 {
		t.Fatalf("prompted again while waiting: %d", got)
	}
	sweep(t, s, tuesday(16, 58)) // 11 minutes later
	if got := eventTypes(r.rulesRepo)["ARRIVAL_PROMPT"]; got != 2 {
		t.Errorf("prompts = %d, want 2 after the wait", got)
	}
}

func TestNoShow_AutomationOffNeverChangesAStatus(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["arrival.automationEnabled"] = false
	b := booked(t, s, 16, 30, "+911")
	sweep(t, s, tuesday(23, 0)) // hours after the end
	got := stored(r, b.ID)
	// Nothing automatic: the booking stays as it was. The only thing that may
	// happen is the single "hasn't arrived" nudge to the owner.
	if got.Status != domain.BookingConfirmed || eventTypes(r.rulesRepo)["ARRIVAL_PROMPT"] > 1 {
		t.Errorf("status %s, events %v", got.Status, eventTypes(r.rulesRepo))
	}
	for typ := range eventTypes(r.rulesRepo) {
		if typ != "CREATED" && typ != "ARRIVAL_PROMPT" {
			t.Errorf("unexpected automatic event %q with automation off", typ)
		}
	}
}

func TestNoShow_AutomaticTwoHoursAfterEnd(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911") // ends 17:00
	sweep(t, s, tuesday(18, 55))      // 1 h 55 after
	if stored(r, b.ID).Status != domain.BookingConfirmed {
		t.Fatal("marked too early")
	}
	sweep(t, s, tuesday(19, 5))
	got := stored(r, b.ID)
	if got.Status != domain.BookingNoShow || got.NoShowAt == nil {
		t.Fatalf("status = %s", got.Status)
	}
	sweep(t, s, tuesday(19, 10)) // run twice
	if eventTypes(r.rulesRepo)["STATUS_NO_SHOW"] != 1 || eventTypes(r.rulesRepo)["STRIKE_RECORDED"] != 1 {
		t.Errorf("events = %v", eventTypes(r.rulesRepo))
	}
}

func TestNoShow_AutomaticCanBeSwitchedOff(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["noshow.autoAfterHours"] = 0
	b := booked(t, s, 16, 30, "+911")
	sweep(t, s, tuesday(23, 0))
	if stored(r, b.ID).Status != domain.BookingConfirmed {
		t.Error("auto no-show is off")
	}
}

func TestNoShow_OwnerStillDecidingOnRunningLateIsNeverMarked(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 20))
	if _, err := s.uc.ReportRunningLate(context.Background(), code(t, r, b), 20); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, tuesday(23, 0))
	if got := stored(r, b.ID); got.Status != domain.BookingConfirmed || eventTypes(r.rulesRepo)["ARRIVAL_PROMPT"] != 0 {
		t.Errorf("status %s events %v", got.Status, eventTypes(r.rulesRepo))
	}
}

// ── Changing a no-show ──────────────────────────────────────────────────────

func markNoShow(t *testing.T, s *rulesShop, id string, at time.Time) {
	t.Helper()
	s.at(at)
	if _, err := s.uc.Transition(context.Background(), id, "shop_1", domain.BookingNoShow, domain.ActorSeller, "no-show", ""); err != nil {
		t.Fatal(err)
	}
}

func TestNoShow_UndoWithinTwoHoursRemovesStrike(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	markNoShow(t, s, b.ID, tuesday(16, 50))
	s.at(tuesday(17, 30))
	got, err := s.uc.UndoNoShow(context.Background(), b.ID, "shop_1")
	if err != nil || got.Status != domain.BookingConfirmed || got.NoShowAt != nil {
		t.Fatalf("%v %v", got, err)
	}
	if eventTypes(r.rulesRepo)["STRIKE_REMOVED"] != 1 {
		t.Error("no STRIKE_REMOVED audit event")
	}
}

func TestNoShow_UndoAfterTwoHoursRefused(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	markNoShow(t, s, b.ID, tuesday(16, 50))
	s.at(tuesday(19, 0))
	if _, err := s.uc.UndoNoShow(context.Background(), b.ID, "shop_1"); !errors.Is(err, ErrNoShowWindowClosed) {
		t.Errorf("err = %v", err)
	}
	if stored(r, b.ID).Status != domain.BookingNoShow {
		t.Error("must stay a no-show")
	}
}

func TestNoShow_UndoWhenSlotWasGivenAway(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	markNoShow(t, s, b.ID, tuesday(16, 50))
	if _, err := s.uc.CreateBooking(context.Background(), ucinterfaces.CreateBookingInput{ // a walk-in takes the slot
		ShopID: "shop_1", ServiceIDs: []string{"cut"}, ResourceID: "ravi", Start: at(16, 30),
		CustomerName: "Walk-in", Source: domain.BookingSourceWalkIn,
	}); err != nil {
		t.Fatal(err)
	}
	s.at(tuesday(17, 0))
	if _, err := s.uc.UndoNoShow(context.Background(), b.ID, "shop_1"); !errors.Is(err, ErrSlotTaken) {
		t.Errorf("err = %v, want slot taken", err)
	}
	if stored(r, b.ID).Status != domain.BookingNoShow {
		t.Error("must stay a no-show")
	}
}

func TestNoShow_ChangeToCompletedWithin24Hours(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	markNoShow(t, s, b.ID, tuesday(19, 0))
	s.at(time.Date(2030, 6, 5, 18, 0, 0, 0, ist)) // 23 h later
	got, err := s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingCompleted, domain.ActorSeller, "done", "")
	if err != nil || got.Status != domain.BookingCompleted {
		t.Fatalf("%v %v", got, err)
	}
	if eventTypes(r.rulesRepo)["STRIKE_REMOVED"] != 1 {
		t.Error("completing a no-show removes the strike")
	}
}

func TestNoShow_ChangeToCompletedAfter24HoursRefused(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	markNoShow(t, s, b.ID, tuesday(19, 0))
	s.at(time.Date(2030, 6, 5, 20, 0, 0, 0, ist)) // 25 h later
	if _, err := s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingCompleted, domain.ActorSeller, "done", ""); !errors.Is(err, ErrNoShowWindowClosed) {
		t.Errorf("err = %v", err)
	}
}

func TestNoShow_OnlyTheOwnerCanChangeIt(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	markNoShow(t, s, b.ID, tuesday(16, 50))
	for _, a := range []domain.BookingEventActor{domain.ActorCustomer, domain.ActorSystem} {
		if _, err := s.uc.Transition(context.Background(), b.ID, "", domain.BookingConfirmed, a, "x", ""); !errors.Is(err, ErrInvalidTransition) {
			t.Errorf("%s: err = %v", a, err)
		}
	}
}

func TestNoShow_UndoOnlyAppliesToNoShows(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	if _, err := s.uc.UndoNoShow(context.Background(), b.ID, "shop_1"); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("err = %v", err)
	}
}

// ── "I'm running late" ──────────────────────────────────────────────────────

func TestRunningLate_OwnerAllowsAndBookingShifts(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 10))
	if _, err := s.uc.ReportRunningLate(context.Background(), code(t, r, b), 20); err != nil {
		t.Fatal(err)
	}
	got, err := s.uc.DecideRunningLate(context.Background(), b.ID, "shop_1", "ALLOW")
	if err != nil {
		t.Fatal(err)
	}
	if !got.StartAt.Equal(tuesday(16, 50)) || got.Status != domain.BookingConfirmed || got.LateDecision == nil {
		t.Errorf("start=%v status=%s", got.StartAt, got.Status)
	}
}

func TestRunningLate_AllowRefusedWhenNextSlotBusy(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.book(at(17, 0), "+910", "", "cut", "ravi")
	b := booked(t, s, 16, 30, "+911")
	s.at(tuesday(16, 10))
	s.uc.ReportRunningLate(context.Background(), code(t, r, b), 20)
	if _, err := s.uc.DecideRunningLate(context.Background(), b.ID, "shop_1", "ALLOW"); !errors.As(err, new(*SlotTakenError)) {
		t.Fatalf("err = %v", err)
	}
	got := stored(r, b.ID)
	if !got.StartAt.Equal(tuesday(16, 30)) || got.LateDecision != nil {
		t.Error("nothing should change; the owner can pick Reschedule instead")
	}
}

func TestRunningLate_RescheduleDoesNotUseUpTheCustomersReschedules(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.maxReschedules"] = 0 // customers may not reschedule at all
	b := booked(t, s, 16, 30, "+911")
	c := code(t, r, b)
	s.at(tuesday(16, 10)) // 20 min before: inside the free-change window too
	s.uc.ReportRunningLate(context.Background(), c, 40)
	if _, err := s.uc.DecideRunningLate(context.Background(), b.ID, "shop_1", "RESCHEDULE"); err != nil {
		t.Fatal(err)
	}
	got, err := s.uc.RescheduleByCode(context.Background(), c, tuesday(18, 0).UTC())
	if err != nil {
		t.Fatalf("an owner-requested move must be allowed: %v", err)
	}
	if got.RescheduleCount != 0 || got.LateDecision != nil {
		t.Errorf("count=%d decision=%v", got.RescheduleCount, got.LateDecision)
	}
}

func TestRunningLate_Validation(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 30, "+911")
	c := code(t, r, b)
	for _, m := range []int{0, -5, 500} {
		if _, err := s.uc.ReportRunningLate(context.Background(), c, m); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%d min: err = %v", m, err)
		}
	}
	if _, err := s.uc.DecideRunningLate(context.Background(), b.ID, "shop_1", "ALLOW"); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("deciding with nothing reported: %v", err)
	}
	s.uc.ReportRunningLate(context.Background(), c, 15)
	if _, err := s.uc.DecideRunningLate(context.Background(), b.ID, "shop_1", "MAYBE"); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("unknown decision: %v", err)
	}
}

// ── During and after the service ────────────────────────────────────────────

func inService(t *testing.T, s *rulesShop, h, m int, phone string) *domain.Booking {
	t.Helper()
	b := booked(t, s, h, m, phone)
	s.at(tuesday(h, m))
	checkIn(t, s, b.ID)
	got, err := s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingInService, domain.ActorSeller, "start", "")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestOverrun_NextCustomerToldAfterTenMinutes(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	a := inService(t, s, 16, 0, "+911") // 16:00-16:30
	nxt := booked(t, s, 16, 30, "+912") // next customer
	sweep(t, s, tuesday(16, 36))        // 6 min over
	if stored(r, nxt.ID).DelayMin != nil {
		t.Fatal("told too early")
	}
	sweep(t, s, tuesday(16, 41)) // 11 min over
	got := stored(r, nxt.ID)
	if got.DelayMin == nil || *got.DelayMin != 11 {
		t.Fatalf("delay = %v", got.DelayMin)
	}
	sweep(t, s, tuesday(16, 42)) // 12 min: not enough change to tell again
	if eventTypes(r.rulesRepo)["OVERRUN_NOTICE"] != 1 {
		t.Errorf("notices = %d, want 1", eventTypes(r.rulesRepo)["OVERRUN_NOTICE"])
	}
	_ = a
}

func TestOverrun_NoNextCustomerNoMessage(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	inService(t, s, 16, 0, "+911")
	sweep(t, s, tuesday(16, 45))
	if eventTypes(r.rulesRepo)["OVERRUN_NOTICE"] != 0 {
		t.Error("nobody to tell")
	}
}

func TestService_AutoCompletedThirtyMinutesAfterPlannedEnd(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	a := inService(t, s, 16, 0, "+911") // ends 16:30
	sweep(t, s, tuesday(16, 55))
	if stored(r, a.ID).Status != domain.BookingInService {
		t.Fatal("completed too early")
	}
	sweep(t, s, tuesday(17, 5))
	if stored(r, a.ID).Status != domain.BookingCompleted {
		t.Fatalf("status = %s", stored(r, a.ID).Status)
	}
	sweep(t, s, tuesday(17, 10))
	if eventTypes(r.rulesRepo)["STATUS_COMPLETED"] != 1 {
		t.Error("completed twice")
	}
}

func TestService_AutoCompleteOffWhenZero(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["service.autoCompleteAfterMin"] = 0
	a := inService(t, s, 16, 0, "+911")
	sweep(t, s, tuesday(20, 0))
	if stored(r, a.ID).Status != domain.BookingInService {
		t.Error("auto-complete is off")
	}
}

func TestService_AutoCompleteDoesNotTeachDurationStats(t *testing.T) {
	s, _ := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	st := &statRecorder{rulesServices: s.svc}
	s.uc.services = st
	a := inService(t, s, 16, 0, "+911")
	sweep(t, s, tuesday(17, 5))
	if st.upserts != 0 {
		t.Error("an automatic completion must not record a duration sample")
	}
	// The owner's own Done does.
	b := inService(t, s, 18, 0, "+912")
	s.at(tuesday(18, 25))
	s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingCompleted, domain.ActorSeller, "done", "")
	if st.upserts == 0 {
		t.Error("the owner's Done should record a sample")
	}
	_ = a
}

type statRecorder struct {
	*rulesServices
	upserts int
}

func (s *statRecorder) UpsertDurationStat(context.Context, *domain.DurationStat) error {
	s.upserts++
	return nil
}

func TestService_DidThisHappenPromptOnceAtEnd(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["noshow.autoAfterHours"] = 0
	booked(t, s, 16, 0, "+911") // never started or marked
	sweep(t, s, tuesday(16, 25))
	if eventTypes(r.rulesRepo)["END_PROMPT"] != 0 {
		t.Fatal("asked before the end")
	}
	sweep(t, s, tuesday(16, 35))
	sweep(t, s, tuesday(16, 50))
	if eventTypes(r.rulesRepo)["END_PROMPT"] != 1 {
		t.Errorf("prompts = %d, want 1", eventTypes(r.rulesRepo)["END_PROMPT"])
	}
}

func TestService_CheckedInButNeverStartedIsAskedNotChanged(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := booked(t, s, 16, 0, "+911")
	s.at(tuesday(16, 0))
	checkIn(t, s, b.ID)
	sweep(t, s, tuesday(23, 0))
	if got := stored(r, b.ID); got.Status != domain.BookingCheckedIn || eventTypes(r.rulesRepo)["END_PROMPT"] != 1 {
		t.Errorf("status %s events %v", got.Status, eventTypes(r.rulesRepo))
	}
}

func TestService_StoppedMidwayNeedsAReason(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	a := inService(t, s, 16, 0, "+911")
	s.at(tuesday(16, 10))
	if _, err := s.uc.Transition(context.Background(), a.ID, "shop_1", domain.BookingIncomplete, domain.ActorSeller, "incomplete", "  "); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("no reason err = %v", err)
	}
	got, err := s.uc.Transition(context.Background(), a.ID, "shop_1", domain.BookingIncomplete, domain.ActorSeller, "incomplete", "Power cut")
	if err != nil || got.Status != domain.BookingIncomplete || got.CancelReason == nil || *got.CancelReason != "Power cut" {
		t.Fatalf("%v %v", got, err)
	}
	if stored(r, a.ID).ActualEnd == nil {
		t.Error("the stop time should be recorded")
	}
	// An incomplete service frees the provider.
	if _, err := s.book(at(16, 10), "+912", "", "cut", "ravi"); err != nil {
		t.Errorf("provider should be free: %v", err)
	}
}

func TestSweep_RunningTwiceChangesNothingMore(t *testing.T) {
	s, r := p3Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	booked(t, s, 16, 30, "+911")
	sweep(t, s, tuesday(19, 5))
	first := len(r.events)
	sweep(t, s, tuesday(19, 6))
	if len(r.events) != first {
		t.Errorf("second run added %d events", len(r.events)-first)
	}
}

var _ = svcbooking.HoldsSlot
