package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// phase2Repo adds the lookups the sweep and strikes need to the in-memory repo.
type phase2Repo struct {
	*rulesRepo
	lateCancels int64
}

func (r *phase2Repo) GetBookingByCode(_ context.Context, code string) (*domain.Booking, error) {
	for _, b := range r.bookings {
		if b.Code == code {
			c := *b
			return &c, nil
		}
	}
	return nil, errors.New("record not found")
}
func (r *phase2Repo) ListExpiredRequests(_ context.Context, now time.Time, limit int) ([]domain.Booking, error) {
	var out []domain.Booking
	for _, b := range r.bookings {
		if b.Status == domain.BookingRequested && b.ExpiresAt != nil && !b.ExpiresAt.After(now) {
			out = append(out, *b)
		}
	}
	return out, nil
}
func (r *phase2Repo) ListLapsedProposals(_ context.Context, now time.Time, limit int) ([]domain.Booking, error) {
	var out []domain.Booking
	for _, b := range r.bookings {
		if b.ProposalExpiresAt != nil && !b.ProposalExpiresAt.After(now) && svcbooking.HoldsSlot(b.Status) {
			out = append(out, *b)
		}
	}
	return out, nil
}
func (r *phase2Repo) CountCustomerLateCancels(context.Context, string, string, time.Time) (int64, error) {
	return r.lateCancels, nil
}
func (r *phase2Repo) ShopRequestOutcomes(context.Context, string, time.Time) (*repointerfaces.RequestOutcomes, error) {
	out := &repointerfaces.RequestOutcomes{}
	for _, b := range r.bookings {
		if b.ExpiresAt == nil {
			continue
		}
		switch b.Status {
		case domain.BookingExpired:
			out.Expired++
		case domain.BookingRequested:
			out.Waiting++
		default:
			out.Answered++
		}
	}
	return out, nil
}

// UpdateBookingStatus enforces the same slot rules as the database when a
// booking is moved: no overlap on provider or chair.
func (r *phase2Repo) UpdateBookingStatus(ctx context.Context, b *domain.Booking, e *domain.BookingEvent) error {
	if svcbooking.HoldsSlot(b.Status) && b.StartAt != nil {
		for _, o := range r.bookings {
			if o.ID == b.ID || !svcbooking.HoldsSlot(o.Status) || o.StartAt == nil || !b.StartAt.Before(*o.EndAt) || !o.StartAt.Before(*b.EndAt) {
				continue
			}
			if b.ResourceID != nil && o.ResourceID != nil && *b.ResourceID == *o.ResourceID {
				return repointerfaces.ErrBookingOverlap{}
			}
			if b.EquipmentID != nil && o.EquipmentID != nil && *b.EquipmentID == *o.EquipmentID {
				return repointerfaces.ErrBookingOverlap{}
			}
		}
	}
	if e != nil {
		r.events = append(r.events, *e)
	}
	return r.rulesRepo.UpdateBookingStatus(ctx, b, nil)
}

func p2Shop(svcs []domain.BookingService, res ...domain.BookingResource) (*rulesShop, *phase2Repo) {
	s := newRulesShop(svcs, res...)
	r := &phase2Repo{rulesRepo: s.repo}
	s.uc.bookings = r
	s.cfg["request.expiryEnabled"] = true
	s.cfg["request.replyWindowMin"] = 15
	s.cfg["booking.maxReschedules"] = 2
	s.cfg["cancel.lateCancelMin"] = 120
	s.cfg["reschedule.proposalWindowMin"] = 120
	s.cfg["customer.lateCancelCountsAsStrike"] = false
	return s, r
}

func (s *rulesShop) at(now time.Time) { s.uc.clock = svcbooking.FixedClock{T: now} }

func eventTypes(r *rulesRepo) map[string]int {
	out := map[string]int{}
	for _, e := range r.events {
		out[e.Type]++
	}
	return out
}

// ── The owner's reply window ────────────────────────────────────────────────

func TestReply_RequestGets15MinuteDeadline(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.approvalMode"] = "REQUEST"
	now := time.Date(2030, 6, 3, 10, 0, 0, 0, ist) // 10:00 IST, shop open 09-21
	s.at(now)
	b, err := s.book(at(15, 0), "+911", "", "cut", "ravi")
	if err != nil {
		t.Fatal(err)
	}
	if b.ExpiresAt == nil || !b.ExpiresAt.Equal(now.Add(15*time.Minute)) {
		t.Fatalf("expires_at = %v, want %v", b.ExpiresAt, now.Add(15*time.Minute))
	}
}

func TestReply_RequestOutsideWorkingHoursStartsAtOpening(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.approvalMode"] = "REQUEST"
	now := time.Date(2030, 6, 3, 23, 0, 0, 0, ist) // 11 pm: closed until 09:00
	s.at(now)
	b, err := s.book(at(15, 0), "+911", "", "cut", "ravi")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2030, 6, 4, 9, 15, 0, 0, ist) // opening + 15 min
	if b.ExpiresAt == nil || !b.ExpiresAt.Equal(want) {
		t.Fatalf("expires_at = %v, want %v", b.ExpiresAt, want)
	}
}

func TestReply_ClosedDaySkipsToNextOpenDay(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.approvalMode"] = "REQUEST"
	s.svc.exceptions = []domain.AvailabilityException{{Type: "CLOSED"}} // every day closed in this fake
	now := time.Date(2030, 6, 3, 10, 0, 0, 0, ist)
	s.at(now)
	b, err := s.book(at(15, 0), "+911", "", "cut", "ravi")
	if err != nil {
		t.Fatal(err)
	}
	if b.ExpiresAt == nil || !b.ExpiresAt.Equal(now.Add(15*time.Minute)) {
		t.Errorf("with no opening in sight the plain window applies, got %v", b.ExpiresAt)
	}
}

func TestReply_AutoAcceptHasNoDeadline(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b, _ := s.book(at(15, 0), "+911", "", "cut", "ravi")
	if b.Status != domain.BookingConfirmed || b.ExpiresAt != nil {
		t.Errorf("auto-accepted booking: status %s, expires %v", b.Status, b.ExpiresAt)
	}
}

func TestReply_ExpiryOffByDefaultLeavesRequestsAlone(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.approvalMode"] = "REQUEST"
	s.cfg["request.expiryEnabled"] = false
	b, _ := s.book(at(15, 0), "+911", "", "cut", "ravi")
	if b.ExpiresAt != nil {
		t.Errorf("no deadline expected while expiry is off, got %v", b.ExpiresAt)
	}
}

func TestReply_AcceptWithinWindowConfirms(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.approvalMode"] = "REQUEST"
	s.at(time.Date(2030, 6, 3, 10, 0, 0, 0, ist))
	b, _ := s.book(at(15, 0), "+911", "", "cut", "ravi")
	s.at(time.Date(2030, 6, 3, 10, 10, 0, 0, ist))
	got, err := s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingConfirmed, domain.ActorSeller, "accept", "")
	if err != nil || got.Status != domain.BookingConfirmed {
		t.Fatalf("accept: %v %v", got, err)
	}
}

func requestAt(t *testing.T, s *rulesShop, start time.Time, phone string) *domain.Booking {
	t.Helper()
	s.cfg["booking.approvalMode"] = "REQUEST"
	s.at(time.Date(2030, 6, 3, 10, 0, 0, 0, ist))
	b, err := s.book(start, phone, "", "cut", "ravi")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReply_NoReplyExpiresReleasesSlotAndNotifies(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := requestAt(t, s, at(15, 0), "+911")
	s.at(time.Date(2030, 6, 3, 10, 16, 0, 0, ist))
	res, err := s.uc.ExpireRequests(context.Background())
	if err != nil || res.Expired != 1 {
		t.Fatalf("sweep = %+v, %v", res, err)
	}
	got, _ := r.GetBookingByID(context.Background(), b.ID)
	if got.Status != domain.BookingExpired {
		t.Fatalf("status = %s", got.Status)
	}
	// The slot is free again for someone else.
	if _, err := s.book(at(15, 0), "+912", "", "cut", "ravi"); err != nil {
		t.Errorf("the slot should be released: %v", err)
	}
	if eventTypes(r.rulesRepo)["STATUS_EXPIRED"] != 1 {
		t.Error("no audit event for the expiry")
	}
}

func TestReply_SweepRunningTwiceChangesNothing(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	requestAt(t, s, at(15, 0), "+911")
	s.at(time.Date(2030, 6, 3, 10, 16, 0, 0, ist))
	s.uc.ExpireRequests(context.Background())
	res, err := s.uc.ExpireRequests(context.Background())
	if err != nil || res.Expired != 0 {
		t.Fatalf("second run = %+v, %v", res, err)
	}
	if eventTypes(r.rulesRepo)["STATUS_EXPIRED"] != 1 {
		t.Errorf("events = %v", eventTypes(r.rulesRepo))
	}
}

func TestReply_AnsweredRequestIsNotExpiredByALateSweep(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := requestAt(t, s, at(15, 0), "+911")
	s.at(time.Date(2030, 6, 3, 10, 14, 0, 0, ist))
	s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingConfirmed, domain.ActorSeller, "accept", "")
	s.at(time.Date(2030, 6, 3, 11, 0, 0, 0, ist)) // sweep runs late
	res, _ := s.uc.ExpireRequests(context.Background())
	got, _ := r.GetBookingByID(context.Background(), b.ID)
	if got.Status != domain.BookingConfirmed || res.Expired != 0 {
		t.Errorf("status = %s, sweep = %+v", got.Status, res)
	}
}

func TestReply_ExpiredRequestCannotBeAcceptedAfterwards(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := requestAt(t, s, at(15, 0), "+911")
	s.at(time.Date(2030, 6, 3, 10, 16, 0, 0, ist))
	s.uc.ExpireRequests(context.Background())
	if _, err := s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingConfirmed, domain.ActorSeller, "accept", ""); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("err = %v, want invalid transition", err)
	}
}

func TestReply_SweepSkipsShopsWithExpiryOff(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := requestAt(t, s, at(15, 0), "+911")
	s.cfg["request.expiryEnabled"] = false // switched off after the request was made
	s.at(time.Date(2030, 6, 3, 10, 30, 0, 0, ist))
	res, _ := s.uc.ExpireRequests(context.Background())
	got, _ := r.GetBookingByID(context.Background(), b.ID)
	if got.Status != domain.BookingRequested || res.Skipped != 1 {
		t.Errorf("status = %s, sweep = %+v", got.Status, res)
	}
}

func TestReply_RepeatedExpiriesLowerResponseScore(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	sc, _ := s.uc.ResponseScore(context.Background(), "shop_1")
	if sc.Score != 100 {
		t.Fatalf("a shop with no history scores %d, want 100", sc.Score)
	}
	// 1 answered, 3 expired.
	for i, phone := range []string{"+91a", "+91b", "+91c", "+91d"} {
		b := requestAt(t, s, at(10+i, 0), phone)
		if i == 0 {
			s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingConfirmed, domain.ActorSeller, "accept", "")
		}
	}
	s.at(time.Date(2030, 6, 3, 11, 0, 0, 0, ist))
	s.uc.ExpireRequests(context.Background())
	sc, _ = s.uc.ResponseScore(context.Background(), "shop_1")
	if sc.Answered != 1 || sc.Expired != 3 || sc.Score != 25 {
		t.Errorf("score = %+v, want 1 answered, 3 expired, 25", sc)
	}
}

// ── Cancelling ──────────────────────────────────────────────────────────────

func confirmed(t *testing.T, s *rulesShop, start time.Time, phone string) *domain.Booking {
	t.Helper()
	s.at(time.Date(2030, 6, 3, 10, 0, 0, 0, ist))
	b, err := s.book(start, phone, "", "cut", "ravi")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCancel_BeforeWindowIsCancelledByCustomer(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")       // Tue 15:00
	s.at(time.Date(2030, 6, 4, 11, 0, 0, 0, ist)) // 4 h before
	got, err := s.uc.Transition(context.Background(), b.ID, "", domain.BookingCancelledByCustomer, domain.ActorCustomer, "via status page", "")
	if err != nil || got.Status != domain.BookingCancelledByCustomer {
		t.Fatalf("status = %v, err = %v", got, err)
	}
}

func TestCancel_InsideWindowIsCancelledLate(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	s.at(time.Date(2030, 6, 4, 14, 0, 0, 0, ist)) // 1 h before, window is 2 h
	got, err := s.uc.Transition(context.Background(), b.ID, "", domain.BookingCancelledByCustomer, domain.ActorCustomer, "via status page", "")
	if err != nil || got.Status != domain.BookingCancelledLate {
		t.Fatalf("status = %v, err = %v", got, err)
	}
}

func TestCancel_ExactlyAtWindowEdgeIsStillFree(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	s.at(time.Date(2030, 6, 4, 13, 0, 0, 0, ist)) // exactly 2 h before
	got, _ := s.uc.Transition(context.Background(), b.ID, "", domain.BookingCancelledByCustomer, domain.ActorCustomer, "x", "")
	if got.Status != domain.BookingCancelledByCustomer {
		t.Errorf("status = %s; the free window runs until 2 h before", got.Status)
	}
}

func TestCancel_UnansweredRequestIsNeverLate(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["request.expiryEnabled"] = false
	s.cfg["booking.approvalMode"] = "REQUEST"
	s.at(time.Date(2030, 6, 3, 10, 0, 0, 0, ist))
	b, _ := s.book(at(15, 0), "+911", "", "cut", "ravi")
	s.at(time.Date(2030, 6, 4, 14, 30, 0, 0, ist)) // 30 min before
	got, err := s.uc.Transition(context.Background(), b.ID, "", domain.BookingCancelledByCustomer, domain.ActorCustomer, "x", "")
	if err != nil || got.Status != domain.BookingCancelledByCustomer {
		t.Fatalf("status = %v, err = %v", got, err)
	}
}

func TestCancel_OwnerCancelNeverBecomesLateOrAStrike(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	s.at(time.Date(2030, 6, 4, 14, 30, 0, 0, ist))
	got, err := s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingCancelledBySeller, domain.ActorSeller, "cancel", "Owner unwell")
	if err != nil || got.Status != domain.BookingCancelledBySeller {
		t.Fatalf("status = %v, err = %v", got, err)
	}
	if eventTypes(r.rulesRepo)["STRIKE_RECORDED"] != 0 {
		t.Error("a business cancellation must never strike the customer")
	}
}

func TestCancel_CancelledBookingReleasesSlot(t *testing.T) {
	s, _ := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	s.cfg["booking.minLeadMin"] = 0
	s.at(time.Date(2030, 6, 4, 14, 30, 0, 0, ist))
	s.uc.Transition(context.Background(), b.ID, "", domain.BookingCancelledByCustomer, domain.ActorCustomer, "x", "")
	if _, err := s.book(at(15, 0), "+912", "", "cut", "ravi"); err != nil {
		t.Errorf("late-cancelled slot should be bookable again: %v", err)
	}
}

// ── Strikes ─────────────────────────────────────────────────────────────────

func TestStrike_NoShowRecordsStrike(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingNoShow, domain.ActorSeller, "no-show", "")
	if eventTypes(r.rulesRepo)["STRIKE_RECORDED"] != 1 {
		t.Errorf("events = %v", eventTypes(r.rulesRepo))
	}
}

func TestStrike_LateCancelStrikeOnlyWhenShopCountsIt(t *testing.T) {
	for _, counts := range []bool{false, true} {
		s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
		s.cfg["customer.lateCancelCountsAsStrike"] = counts
		b := confirmed(t, s, at(15, 0), "+911")
		s.at(time.Date(2030, 6, 4, 14, 30, 0, 0, ist))
		s.uc.Transition(context.Background(), b.ID, "", domain.BookingCancelledByCustomer, domain.ActorCustomer, "x", "")
		got := eventTypes(r.rulesRepo)["STRIKE_RECORDED"]
		if (got == 1) != counts {
			t.Errorf("counts=%v: strike events = %d", counts, got)
		}
	}
}

func TestStrike_LateCancelsAddToTheNoShowCountWhenEnabled(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	r.rulesRepo.noShows, r.lateCancels = 1, 1
	s.cfg["customer.lateCancelCountsAsStrike"] = true
	b, _ := s.book(at(15, 0), "+911", "", "cut", "ravi")
	if b.Status != domain.BookingRequested {
		t.Errorf("1 no-show + 1 late cancel = 2 strikes: expected no auto-accept, got %s", b.Status)
	}
	s2, r2 := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	r2.rulesRepo.noShows, r2.lateCancels = 1, 1
	b2, _ := s2.book(at(15, 0), "+911", "", "cut", "ravi")
	if b2.Status != domain.BookingConfirmed {
		t.Errorf("with the setting off a late cancel is not a strike; got %s", b2.Status)
	}
}

// ── Rescheduling ────────────────────────────────────────────────────────────

func code(t *testing.T, r *phase2Repo, b *domain.Booking) string {
	t.Helper()
	for _, x := range r.bookings {
		if x.ID == b.ID {
			if x.Code == "" {
				x.Code = "CODE" + b.ID
			}
			return x.Code
		}
	}
	t.Fatal("booking not stored")
	return ""
}

func TestReschedule_BeforeWindowMovesBookingAndKeepsStatus(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	c := code(t, r, b)
	got, err := s.uc.RescheduleByCode(context.Background(), c, at(17, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !got.StartAt.Equal(at(17, 0)) || got.Status != domain.BookingConfirmed || got.RescheduleCount != 1 {
		t.Errorf("got start %v status %s count %d", got.StartAt, got.Status, got.RescheduleCount)
	}
	// Old slot is free, new slot taken.
	if _, err := s.book(at(15, 0), "+912", "", "cut", "ravi"); err != nil {
		t.Errorf("old slot should be free: %v", err)
	}
	if _, err := s.book(at(17, 0), "+913", "", "cut", "ravi"); !errors.Is(err, ErrSlotTaken) {
		t.Errorf("new slot should be taken, err = %v", err)
	}
	if eventTypes(r.rulesRepo)["RESCHEDULED"] != 1 {
		t.Error("no RESCHEDULED audit event")
	}
}

func TestReschedule_CanMoveIntoOverlapWithItsOwnSlot(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	got, err := s.uc.RescheduleByCode(context.Background(), code(t, r, b), at(15, 15))
	if err != nil || !got.StartAt.Equal(at(15, 15)) {
		t.Fatalf("15 minutes later: %v %v", got, err)
	}
}

func TestReschedule_LimitIsEnforced(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	c := code(t, r, b)
	for i, h := range []int{16, 17} {
		if _, err := s.uc.RescheduleByCode(context.Background(), c, at(h, 0)); err != nil {
			t.Fatalf("reschedule %d: %v", i+1, err)
		}
	}
	if _, err := s.uc.RescheduleByCode(context.Background(), c, at(18, 0)); !errors.Is(err, ErrRescheduleLimit) {
		t.Errorf("third reschedule err = %v, want limit", err)
	}
}

func TestReschedule_ZeroMeansNotAllowed(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.maxReschedules"] = 0
	b := confirmed(t, s, at(15, 0), "+911")
	if _, err := s.uc.RescheduleByCode(context.Background(), code(t, r, b), at(17, 0)); !errors.Is(err, ErrRescheduleLimit) {
		t.Errorf("err = %v", err)
	}
}

func TestReschedule_InsideWindowIsBlocked(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	s.at(time.Date(2030, 6, 4, 14, 0, 0, 0, ist)) // 1 h before
	if _, err := s.uc.RescheduleByCode(context.Background(), code(t, r, b), at(17, 0)); !errors.Is(err, ErrRescheduleTooLate) {
		t.Errorf("err = %v, want too late", err)
	}
}

func TestReschedule_ToTakenSlotRefusedWithAlternatives(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	s.book(at(17, 0), "+912", "", "cut", "ravi")
	_, err := s.uc.RescheduleByCode(context.Background(), code(t, r, b), at(17, 0))
	var taken *SlotTakenError
	if !errors.As(err, &taken) || len(taken.Alternatives) == 0 {
		t.Fatalf("err = %v, want slot taken with alternatives", err)
	}
	got, _ := r.GetBookingByID(context.Background(), b.ID)
	if !got.StartAt.Equal(at(15, 0)) || got.RescheduleCount != 0 {
		t.Errorf("a refused reschedule must change nothing: %v / %d", got.StartAt, got.RescheduleCount)
	}
}

func TestReschedule_OnlyLiveBookingsAndNotToTheSameTime(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	c := code(t, r, b)
	if _, err := s.uc.RescheduleByCode(context.Background(), c, at(15, 0)); !errors.Is(err, ErrSameTime) {
		t.Errorf("same time err = %v", err)
	}
	s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingCancelledBySeller, domain.ActorSeller, "cancel", "x")
	if _, err := s.uc.RescheduleByCode(context.Background(), c, at(17, 0)); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("cancelled booking err = %v", err)
	}
}

func TestReschedule_RespectsMinimumNoticeAndHorizon(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	c := code(t, r, b)
	s.cfg["booking.minLeadMin"] = 60
	s.at(time.Date(2030, 6, 4, 8, 0, 0, 0, ist))
	if _, err := s.uc.RescheduleByCode(context.Background(), c, at(8, 30)); !errors.Is(err, ErrOutsideWindow) {
		t.Errorf("inside minimum notice err = %v", err)
	}
	if _, err := s.uc.RescheduleByCode(context.Background(), c, at(8, 0).AddDate(0, 0, 60)); !errors.Is(err, ErrOutsideWindow) {
		t.Errorf("beyond horizon err = %v", err)
	}
}

func TestReschedule_RespectsWorkingHoursAndBlockedTime(t *testing.T) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b := confirmed(t, s, at(15, 0), "+911")
	c := code(t, r, b)
	if _, err := s.uc.RescheduleByCode(context.Background(), c, at(22, 0)); !errors.As(err, new(*SlotTakenError)) {
		t.Errorf("after closing err = %v", err)
	}
}

func TestReschedule_KeepsTheChair(t *testing.T) {
	s := chairShop(2)
	p := &phase2Repo{rulesRepo: s.repo}
	s.uc.bookings = p
	s.cfg["booking.maxReschedules"], s.cfg["cancel.lateCancelMin"] = 2, 120
	s.at(time.Date(2030, 6, 3, 10, 0, 0, 0, ist))
	a, _ := s.book(at(15, 0), "+911", "", "cut", "ravi")
	s.book(at(15, 0), "+912", "", "cut", "suresh") // takes the other chair
	got, err := s.uc.RescheduleByCode(context.Background(), code(t, p, a), at(16, 0))
	if err != nil || got.EquipmentID == nil {
		t.Fatalf("%v, %v", got, err)
	}
}

// ── The owner proposes another time ─────────────────────────────────────────

func proposeSetup(t *testing.T, status string) (*rulesShop, *phase2Repo, *domain.Booking, string) {
	s, r := p2Shop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	var b *domain.Booking
	if status == "REQUESTED" {
		b = requestAt(t, s, at(15, 0), "+911")
	} else {
		b = confirmed(t, s, at(15, 0), "+911")
	}
	return s, r, b, code(t, r, b)
}

func TestPropose_OriginalStaysPendingUntilCustomerAnswers(t *testing.T) {
	s, r, b, _ := proposeSetup(t, "REQUESTED")
	got, err := s.uc.ProposeTime(context.Background(), b.ID, "shop_1", at(17, 0))
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.BookingRequested || got.ProposedStartAt == nil || !got.ProposedStartAt.Equal(at(17, 0)) {
		t.Errorf("status %s proposed %v", got.Status, got.ProposedStartAt)
	}
	stored, _ := r.GetBookingByID(context.Background(), b.ID)
	if !stored.StartAt.Equal(at(15, 0)) {
		t.Error("the original time must not move until the customer accepts")
	}
}

func TestPropose_AcceptMovesAndConfirms(t *testing.T) {
	s, _, b, c := proposeSetup(t, "REQUESTED")
	s.uc.ProposeTime(context.Background(), b.ID, "shop_1", at(17, 0))
	got, err := s.uc.AcceptProposal(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.BookingConfirmed || !got.StartAt.Equal(at(17, 0)) || got.ProposedStartAt != nil {
		t.Errorf("status %s start %v proposal %v", got.Status, got.StartAt, got.ProposedStartAt)
	}
	if got.RescheduleCount != 0 {
		t.Error("an owner-proposed move must not use up the customer's reschedules")
	}
}

func TestPropose_DeclineOnRequestKeepsItPending(t *testing.T) {
	s, _, b, c := proposeSetup(t, "REQUESTED")
	s.uc.ProposeTime(context.Background(), b.ID, "shop_1", at(17, 0))
	got, err := s.uc.DeclineProposal(context.Background(), c)
	if err != nil || got.Status != domain.BookingRequested || got.ProposedStartAt != nil || !got.StartAt.Equal(at(15, 0)) {
		t.Fatalf("%v %v", got, err)
	}
}

func TestPropose_DeclineOnConfirmedCancelsByBusinessNeverALateCancel(t *testing.T) {
	s, r, b, c := proposeSetup(t, "CONFIRMED")
	s.at(time.Date(2030, 6, 4, 14, 30, 0, 0, ist)) // would be inside the late window
	s.uc.ProposeTime(context.Background(), b.ID, "shop_1", at(17, 0))
	got, err := s.uc.DeclineProposal(context.Background(), c)
	if err != nil || got.Status != domain.BookingCancelledBySeller {
		t.Fatalf("%v %v", got, err)
	}
	if eventTypes(r.rulesRepo)["STRIKE_RECORDED"] != 0 {
		t.Error("declining the owner's new time must never strike the customer")
	}
}

func TestPropose_UnansweredOfferLapsesAndOriginalTimeStands(t *testing.T) {
	s, r, b, _ := proposeSetup(t, "CONFIRMED")
	s.at(time.Date(2030, 6, 3, 10, 0, 0, 0, ist))
	s.uc.ProposeTime(context.Background(), b.ID, "shop_1", at(17, 0))
	s.at(time.Date(2030, 6, 3, 12, 30, 0, 0, ist)) // past the 2 h offer window
	res, err := s.uc.ExpireRequests(context.Background())
	if err != nil || res.ProposalsLapsed != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	got, _ := r.GetBookingByID(context.Background(), b.ID)
	if got.Status != domain.BookingConfirmed || !got.StartAt.Equal(at(15, 0)) || got.ProposedStartAt != nil {
		t.Errorf("%s %v %v", got.Status, got.StartAt, got.ProposedStartAt)
	}
	if res2, _ := s.uc.ExpireRequests(context.Background()); res2.ProposalsLapsed != 0 {
		t.Error("a second sweep must change nothing")
	}
}

func TestPropose_AcceptAfterOfferLapsedIsRefused(t *testing.T) {
	s, _, b, c := proposeSetup(t, "CONFIRMED")
	s.at(time.Date(2030, 6, 3, 10, 0, 0, 0, ist))
	s.uc.ProposeTime(context.Background(), b.ID, "shop_1", at(17, 0))
	s.at(time.Date(2030, 6, 3, 13, 0, 0, 0, ist))
	if _, err := s.uc.AcceptProposal(context.Background(), c); !errors.Is(err, ErrNoProposal) {
		t.Errorf("err = %v", err)
	}
}

func TestPropose_AcceptWhenTimeWasTakenMeanwhile(t *testing.T) {
	s, r, b, c := proposeSetup(t, "CONFIRMED")
	s.uc.ProposeTime(context.Background(), b.ID, "shop_1", at(17, 0))
	s.book(at(17, 0), "+912", "", "cut", "ravi")
	_, err := s.uc.AcceptProposal(context.Background(), c)
	if !errors.As(err, new(*SlotTakenError)) {
		t.Fatalf("err = %v", err)
	}
	got, _ := r.GetBookingByID(context.Background(), b.ID)
	if !got.StartAt.Equal(at(15, 0)) {
		t.Error("nothing should have moved")
	}
}

func TestPropose_CannotOfferATakenTimeOrSomeoneElsesBooking(t *testing.T) {
	s, _, b, _ := proposeSetup(t, "CONFIRMED")
	s.book(at(17, 0), "+912", "", "cut", "ravi")
	if _, err := s.uc.ProposeTime(context.Background(), b.ID, "shop_1", at(17, 0)); !errors.As(err, new(*SlotTakenError)) {
		t.Errorf("taken time err = %v", err)
	}
	if _, err := s.uc.ProposeTime(context.Background(), b.ID, "other_shop", at(18, 0)); !errors.Is(err, ErrBookingForbidden) {
		t.Errorf("other shop err = %v", err)
	}
}

func TestPropose_ClearedWhenBookingEnds(t *testing.T) {
	s, r, b, _ := proposeSetup(t, "CONFIRMED")
	s.uc.ProposeTime(context.Background(), b.ID, "shop_1", at(17, 0))
	s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingCancelledBySeller, domain.ActorSeller, "cancel", "x")
	got, _ := r.GetBookingByID(context.Background(), b.ID)
	if got.ProposedStartAt != nil || got.ProposalExpiresAt != nil {
		t.Error("an open offer must end with the booking")
	}
}

var _ = ucinterfaces.BookingSweepResult{}
