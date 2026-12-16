package usecase

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/gorm"
)

// ── An in-memory shop that enforces overlaps the way the database does ──────

var ist = time.FixedZone("IST", 5*3600+1800)

// rulesNow is 00:00 IST on Mon 3 Jun 2030; the shop is tested on Tue 4 Jun.
var rulesNow = time.Date(2030, 6, 3, 0, 0, 0, 0, ist)

// at returns hh:mm IST on the test day (Tue 4 Jun 2030).
// testDay is the date the handler passes: UTC midnight of the calendar day.
var testDay = time.Date(2030, 6, 4, 0, 0, 0, 0, time.UTC)

func at(h, m int) time.Time { return time.Date(2030, 6, 4, h, m, 0, 0, ist).UTC() }

type rulesRepo struct {
	repointerfaces.BookingRepository
	bookings []*domain.Booking
	events   []domain.BookingEvent
	blocked  map[string]bool // phone
	noShows  int64
	n        int
}

func (r *rulesRepo) holds(b *domain.Booking) bool { return svcbooking.HoldsSlot(b.Status) }

func (r *rulesRepo) CreateBooking(_ context.Context, b *domain.Booking) error {
	for _, o := range r.bookings {
		if !r.holds(o) || b.StartAt == nil || o.StartAt == nil || !b.StartAt.Before(*o.EndAt) || !o.StartAt.Before(*b.EndAt) {
			continue
		}
		if b.ResourceID != nil && o.ResourceID != nil && *b.ResourceID == *o.ResourceID {
			return repointerfaces.ErrBookingOverlap{}
		}
		if b.EquipmentID != nil && o.EquipmentID != nil && *b.EquipmentID == *o.EquipmentID {
			return repointerfaces.ErrBookingOverlap{}
		}
	}
	if b.IdempotencyKey != nil {
		for _, o := range r.bookings {
			if o.IdempotencyKey != nil && *o.IdempotencyKey == *b.IdempotencyKey && o.ShopID == b.ShopID {
				return repointerfaces.ErrBookingDuplicate{}
			}
		}
	}
	r.n++
	b.ID = fmt.Sprintf("bkg_%d", r.n)
	r.bookings = append(r.bookings, b)
	return nil
}
func (r *rulesRepo) CountInServiceByResource(_ context.Context, resourceID, excludeID string) (int64, error) {
	var n int64
	for _, b := range r.bookings {
		if b.ID != excludeID && b.Status == domain.BookingInService && b.ResourceID != nil && *b.ResourceID == resourceID {
			n++
		}
	}
	return n, nil
}
func (r *rulesRepo) CodeExists(context.Context, string) (bool, error) { return false, nil }
func (r *rulesRepo) AppendEvent(_ context.Context, e *domain.BookingEvent) error {
	r.events = append(r.events, *e)
	return nil
}
func (r *rulesRepo) GetBookingByID(_ context.Context, id string) (*domain.Booking, error) {
	for _, b := range r.bookings {
		if b.ID == id {
			c := *b
			return &c, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}
func (r *rulesRepo) UpdateBookingStatus(_ context.Context, b *domain.Booking, _ *domain.BookingEvent) error {
	for _, o := range r.bookings {
		if o.ID == b.ID {
			if o.Version != b.Version {
				return repointerfaces.ErrBookingStale{}
			}
			b.Version++
			c := *b
			*o = c
			return nil
		}
	}
	return gorm.ErrRecordNotFound
}
func (r *rulesRepo) GetBookingByIdempotencyKey(_ context.Context, shop, key string) (*domain.Booking, error) {
	for _, b := range r.bookings {
		if b.ShopID == shop && b.IdempotencyKey != nil && *b.IdempotencyKey == key {
			return b, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}
func (r *rulesRepo) ListActiveByResource(_ context.Context, id string, from, to time.Time) ([]domain.Booking, error) {
	var out []domain.Booking
	for _, b := range r.bookings {
		if r.holds(b) && b.ResourceID != nil && *b.ResourceID == id && !b.StartAt.Before(from) && b.StartAt.Before(to) {
			out = append(out, *b)
		}
	}
	return out, nil
}
func (r *rulesRepo) ListActiveByEquipment(_ context.Context, id string, from, to time.Time) ([]domain.Booking, error) {
	var out []domain.Booking
	for _, b := range r.bookings {
		if r.holds(b) && b.EquipmentID != nil && *b.EquipmentID == id && b.StartAt.Before(to) && b.EndAt.After(from) {
			out = append(out, *b)
		}
	}
	return out, nil
}
func (r *rulesRepo) CountActiveByResourceInRange(_ context.Context, ids []string, from, to time.Time) (map[string]int, error) {
	out := map[string]int{}
	for _, b := range r.bookings {
		if r.holds(b) && b.ResourceID != nil && !b.StartAt.Before(from) && b.StartAt.Before(to) {
			out[*b.ResourceID]++
		}
	}
	return out, nil
}
func (r *rulesRepo) ListBlocks(context.Context, string, string, time.Time, time.Time) ([]domain.BookingBlock, error) {
	return nil, nil
}
func (r *rulesRepo) CountActiveForCustomer(context.Context, string, string) (int64, error) {
	return 0, nil
}
func (r *rulesRepo) IsCustomerBlocked(_ context.Context, _, _, phone string) (bool, error) {
	return r.blocked[phone], nil
}
func (r *rulesRepo) CountCustomerNoShows(context.Context, string, string, time.Time) (int64, error) {
	return r.noShows, nil
}
func (r *rulesRepo) CountCustomerActiveInRange(_ context.Context, shop, cust, phone string, from, to time.Time) (int64, error) {
	var n int64
	for _, b := range r.bookings {
		if b.ShopID == shop && r.holds(b) && b.CustomerPhone == phone && !b.StartAt.Before(from) && b.StartAt.Before(to) {
			n++
		}
	}
	return n, nil
}
func (r *rulesRepo) ListCustomerOverlapping(_ context.Context, _, phone string, from, to time.Time) ([]domain.Booking, error) {
	var out []domain.Booking
	for _, b := range r.bookings {
		if r.holds(b) && b.CustomerPhone == phone && b.StartAt.Before(to) && b.EndAt.After(from) {
			out = append(out, *b)
		}
	}
	return out, nil
}

type rulesServices struct {
	repointerfaces.BookingServiceRepository
	services   []domain.BookingService
	resources  []domain.BookingResource
	exceptions []domain.AvailabilityException
	prices     map[string]domain.ProviderPrice // resource|service
	rules      []domain.AvailabilityRule       // working-hours rules (with breaks)
}

func (s *rulesServices) GetResource(_ context.Context, id string) (*domain.BookingResource, error) {
	for i := range s.resources {
		if s.resources[i].ID == id {
			return &s.resources[i], nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}
func (s *rulesServices) GetService(_ context.Context, id string) (*domain.BookingService, error) {
	for i := range s.services {
		if s.services[i].ID == id {
			return &s.services[i], nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}
func (s *rulesServices) ListServicesByShop(context.Context, string, bool) ([]domain.BookingService, error) {
	return s.services, nil
}
func (s *rulesServices) ListResourcesByShop(context.Context, string, bool) ([]domain.BookingResource, error) {
	return s.resources, nil
}
func (s *rulesServices) GetCategoryIDBySubCategory(context.Context, string) (string, error) {
	return "", nil
}
func (s *rulesServices) ListAvailabilityRules(context.Context, string, string) ([]domain.AvailabilityRule, error) {
	return s.rules, nil
}
func (s *rulesServices) ListAvailabilityExceptions(context.Context, string, string, time.Time) ([]domain.AvailabilityException, error) {
	return s.exceptions, nil
}
func (s *rulesServices) GetShopHours(context.Context, string) (string, string, bool, error) {
	return "", "", false, nil
}
func (s *rulesServices) GetDurationStat(context.Context, string, string) (*domain.DurationStat, error) {
	return nil, errors.New("none")
}
func (s *rulesServices) GetProviderPrice(_ context.Context, res, svc string) (*domain.ProviderPrice, error) {
	if p, ok := s.prices[res+"|"+svc]; ok {
		return &p, nil
	}
	return nil, nil
}

type rulesConfig struct {
	visitFakeConfig
	v svcbooking.ResolvedConfig
}

func (c rulesConfig) Resolve(context.Context, ucinterfaces.ConfigScope) (svcbooking.ResolvedConfig, error) {
	out := svcbooking.ResolvedConfig{}
	for k, v := range c.v {
		out[k] = v
	}
	return out, nil
}

func baseRulesConfig() svcbooking.ResolvedConfig {
	return svcbooking.ResolvedConfig{
		"booking.enabled": true, "booking.timezone": "Asia/Kolkata", "booking.approvalMode": "AUTO_CONFIRM",
		"duration.minSamples": 5, "duration.fallbackMultiplier": 1.0, "duration.predictionPercentile": 50,
		"slot.planningPercentile": 80, "slot.bufferMin": 0, "slot.stepMin": 15, "slack.mode": "NONE",
		"booking.minLeadMin": 60, "booking.maxAdvanceDays": 30, "customer.maxActivePerShop": 10,
		"availability.defaultOpen": "09:00", "availability.defaultClose": "21:00",
		"slot.lowPriorityEnabled": true, "slot.lowPriorityShowBelow": 3, "slot.alternatives": 3,
		"customer.maxActivePerShopPerDay": 2, "customer.noShowWindowDays": 180,
		"customer.noShowsNeedConfirmAt": 2, "customer.noShowsNeedApprovalAt": 3,
		"customer.noShowPolicy": "REQUIRE_APPROVAL", "payments.enabled": false,
	}
}

type rulesShop struct {
	uc   *bookingUseCase
	repo *rulesRepo
	svc  *rulesServices
	cfg  svcbooking.ResolvedConfig
}

func svcDef(id string, minutes int) domain.BookingService {
	return domain.BookingService{ID: id, ShopID: "shop_1", Name: id, Active: true, MenuDurationMin: minutes, Mode: domain.BookingModeSlot}
}

func staffDef(id string) domain.BookingResource {
	return domain.BookingResource{ID: id, ShopID: "shop_1", Name: id, Active: true, Type: "STAFF"}
}

func newRulesShop(svcs []domain.BookingService, res ...domain.BookingResource) *rulesShop {
	s := &rulesShop{
		repo: &rulesRepo{blocked: map[string]bool{}},
		svc:  &rulesServices{services: svcs, resources: res, prices: map[string]domain.ProviderPrice{}},
		cfg:  baseRulesConfig(),
	}
	s.uc = &bookingUseCase{bookings: s.repo, services: s.svc, clock: svcbooking.FixedClock{T: rulesNow}}
	s.uc.config = rulesConfigRef{s: s}
	return s
}

// rulesConfigRef reads the shop's config at call time so tests can change it.
type rulesConfigRef struct {
	visitFakeConfig
	s *rulesShop
}

func (c rulesConfigRef) Resolve(ctx context.Context, sc ucinterfaces.ConfigScope) (svcbooking.ResolvedConfig, error) {
	return rulesConfig{v: c.s.cfg}.Resolve(ctx, sc)
}
func (c rulesConfigRef) ResolveMany(ctx context.Context, sc []ucinterfaces.ConfigScope) (map[ucinterfaces.ConfigScope]svcbooking.ResolvedConfig, error) {
	return nil, errors.New("unused")
}

func (s *rulesShop) book(start time.Time, phone, key string, svcID string, resource string) (*domain.Booking, error) {
	return s.uc.CreateBooking(context.Background(), ucinterfaces.CreateBookingInput{
		ShopID: "shop_1", ServiceIDs: []string{svcID}, ResourceID: resource, Start: start,
		CustomerName: "Cust", CustomerPhone: phone, Source: domain.BookingSourceWeb, IdempotencyKey: key,
	})
}

func (s *rulesShop) slots(svcID, resource string) []ucinterfaces.AvailabilitySlot {
	out, err := s.uc.AvailableSlots(context.Background(), "shop_1", []string{svcID}, resource, testDay)
	if err != nil {
		panic(err)
	}
	return out
}

func hasStart(slots []ucinterfaces.AvailabilitySlot, t time.Time) bool {
	for _, s := range slots {
		if s.Start.Equal(t) {
			return true
		}
	}
	return false
}

// ── Making a booking ────────────────────────────────────────────────────────

func TestBook_TwoCustomersSameSlot_SecondGetsJustTakenAndThreeAlternatives(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	if _, err := s.book(at(10, 0), "+911", "", "cut", "ravi"); err != nil {
		t.Fatalf("first booking: %v", err)
	}
	_, err := s.book(at(10, 0), "+912", "", "cut", "ravi")
	if !errors.Is(err, ErrSlotTaken) {
		t.Fatalf("second booking err = %v, want slot taken", err)
	}
	var taken *SlotTakenError
	if !errors.As(err, &taken) {
		t.Fatalf("error carries no alternatives: %T", err)
	}
	if len(taken.Alternatives) != 3 {
		t.Fatalf("alternatives = %d, want 3", len(taken.Alternatives))
	}
	for _, a := range taken.Alternatives {
		if a.Start.Equal(at(10, 0)) {
			t.Errorf("the taken slot was offered again")
		}
	}
}

func TestBook_RetriedRequestReturnsSameBooking(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	first, err := s.book(at(10, 0), "+911", "key-1", "cut", "ravi")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.book(at(10, 0), "+911", "key-1", "cut", "ravi")
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if second.ID != first.ID || len(s.repo.bookings) != 1 {
		t.Errorf("retry made a second booking (%s vs %s, %d rows)", first.ID, second.ID, len(s.repo.bookings))
	}
}

func TestBook_RaceOnSameKeyReturnsTheWinner(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	winner, _ := s.book(at(10, 0), "+911", "key-r", "cut", "ravi")
	// The loser did not see the winner at lookup time but hits the unique key.
	s.uc.bookings = &raceRepo{rulesRepo: s.repo, hideOnce: true}
	got, err := s.book(at(11, 0), "+911", "key-r", "cut", "ravi")
	if err != nil || got.ID != winner.ID {
		t.Fatalf("got %v, %v; want the winning booking %s", got, err, winner.ID)
	}
}

// raceRepo hides the existing key on the first lookup, as if the other
// request committed a moment later.
type raceRepo struct {
	*rulesRepo
	hideOnce bool
}

func (r *raceRepo) GetBookingByIdempotencyKey(ctx context.Context, shop, key string) (*domain.Booking, error) {
	if r.hideOnce {
		r.hideOnce = false
		return nil, gorm.ErrRecordNotFound
	}
	return r.rulesRepo.GetBookingByIdempotencyKey(ctx, shop, key)
}

func TestBook_SlotWithinMinimumNoticeIsNotOffered(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.minLeadMin"] = 24*60 + 11*60 // opening 09:00 tomorrow is inside the notice
	slots := s.slots("cut", "ravi")
	if hasStart(slots, at(9, 0)) || hasStart(slots, at(10, 45)) {
		t.Error("a slot inside the minimum notice was offered")
	}
	if !hasStart(slots, at(11, 30)) {
		t.Error("a slot past the minimum notice should be offered")
	}
	if _, err := s.book(at(9, 0), "+911", "", "cut", "ravi"); !errors.Is(err, ErrOutsideWindow) {
		t.Errorf("booking inside the notice err = %v, want outside window", err)
	}
}

func TestBook_BeyondHorizonNothingOfferedAndRefused(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.maxAdvanceDays"] = 0
	if got := s.slots("cut", "ravi"); len(got) != 0 {
		t.Errorf("slots beyond the horizon = %d, want 0", len(got))
	}
	if _, err := s.book(at(10, 0), "+911", "", "cut", "ravi"); !errors.Is(err, ErrOutsideWindow) {
		t.Errorf("err = %v, want outside window", err)
	}
}

func TestSlots_ServiceLongerThanFreeGapNotOffered(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30), svcDef("colour", 90)}, staffDef("ravi"))
	// Free 11:30-12:30 only: a 60-minute gap between two bookings.
	s.book(at(9, 0), "+9", "", "cut", "ravi")
	s.repo.bookings[0].StartAt, s.repo.bookings[0].EndAt = ptr(at(9, 0)), ptr(at(11, 30))
	s.repo.bookings = append(s.repo.bookings, &domain.Booking{ID: "x", ShopID: "shop_1", ResourceID: sptr("ravi"), Status: domain.BookingConfirmed, StartAt: ptr(at(12, 30)), EndAt: ptr(at(21, 0))})
	if got := s.slots("colour", "ravi"); len(got) != 0 {
		t.Errorf("a 90-minute service was offered in a 60-minute gap: %d slots", len(got))
	}
	if got := s.slots("cut", "ravi"); len(got) == 0 {
		t.Error("a 30-minute service should fit the 60-minute gap")
	}
}

func TestBook_AcceptingBookingsOff(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.enabled"] = false
	if _, err := s.uc.AvailableSlots(context.Background(), "shop_1", []string{"cut"}, "", testDay); !errors.Is(err, ErrBookingDisabled) {
		t.Errorf("slots err = %v", err)
	}
	if _, err := s.book(at(10, 0), "+911", "", "cut", "ravi"); !errors.Is(err, ErrBookingDisabled) {
		t.Errorf("book err = %v", err)
	}
}

func TestBook_ClosedDayHasNoSlots(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.svc.exceptions = []domain.AvailabilityException{{Type: "CLOSED"}}
	if got := s.slots("cut", ""); len(got) != 0 {
		t.Errorf("slots on a holiday = %d, want 0", len(got))
	}
}

func TestBook_OverlapWithOwnBookingWarnsThenAllowsOnConfirm(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"), staffDef("suresh"))
	s.book(at(10, 0), "+911", "", "cut", "ravi")
	_, err := s.book(at(10, 15), "+911", "", "cut", "suresh")
	var ov *CustomerOverlapError
	if !errors.As(err, &ov) || len(ov.Existing) != 1 {
		t.Fatalf("err = %v, want an overlap warning", err)
	}
	_, err = s.uc.CreateBooking(context.Background(), ucinterfaces.CreateBookingInput{
		ShopID: "shop_1", ServiceIDs: []string{"cut"}, ResourceID: "suresh", Start: at(10, 15),
		CustomerPhone: "+911", Source: domain.BookingSourceWeb, ConfirmOverlap: true,
	})
	if err != nil {
		t.Fatalf("confirmed overlap should be allowed: %v", err)
	}
}

func TestBook_CustomerOnShopBlockedListIsRefusedNeutrally(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.repo.blocked["+911"] = true
	_, err := s.book(at(10, 0), "+911", "", "cut", "ravi")
	if !errors.Is(err, ErrCustomerBlocked) {
		t.Fatalf("err = %v", err)
	}
	for _, word := range []string{"block", "strike", "no-show"} {
		if contains(err.Error(), word) {
			t.Errorf("message %q gives the reason away (%s)", err.Error(), word)
		}
	}
}

func TestBook_LimitsTwoActivePerShopPerDay(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.book(at(10, 0), "+911", "", "cut", "ravi")
	s.book(at(12, 0), "+911", "", "cut", "ravi")
	if _, err := s.book(at(15, 0), "+911", "", "cut", "ravi"); !errors.Is(err, ErrTooManyActive) {
		t.Errorf("third booking that day err = %v, want too many", err)
	}
	// A different day is fine.
	next := at(10, 0).AddDate(0, 0, 1)
	if _, err := s.book(next, "+911", "", "cut", "ravi"); err != nil {
		t.Errorf("next day: %v", err)
	}
}

func TestBook_NoShowHistoryRules(t *testing.T) {
	cases := []struct {
		name    string
		noShows int64
		policy  string
		want    domain.BookingStatus
		refused bool
	}{
		{"0 no-shows auto-accepted", 0, "REQUIRE_APPROVAL", domain.BookingConfirmed, false},
		{"1 no-show auto-accepted", 1, "REQUIRE_APPROVAL", domain.BookingConfirmed, false},
		{"2 no-shows never auto-accepted", 2, "REQUIRE_APPROVAL", domain.BookingRequested, false},
		{"3 no-shows need owner approval", 3, "REQUIRE_APPROVAL", domain.BookingRequested, false},
		{"3 no-shows refused when shop blocks", 3, "BLOCK", "", true},
		{"2 no-shows still allowed when shop blocks at 3", 2, "BLOCK", domain.BookingRequested, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
			s.repo.noShows = tc.noShows
			s.cfg["customer.noShowPolicy"] = tc.policy
			b, err := s.book(at(10, 0), "+911", "", "cut", "ravi")
			if tc.refused {
				if !errors.Is(err, ErrCustomerBlocked) {
					t.Fatalf("err = %v, want refusal", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if b.Status != tc.want {
				t.Errorf("status = %s, want %s", b.Status, tc.want)
			}
			if tc.want == domain.BookingRequested {
				found := false
				for _, e := range s.repo.events {
					found = found || e.Type == "APPROVAL_REQUIRED"
				}
				if !found {
					t.Error("no APPROVAL_REQUIRED audit event")
				}
			}
		})
	}
}

func TestBook_RequestModeStartsPending(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["booking.approvalMode"] = "REQUEST"
	b, err := s.book(at(10, 0), "+911", "", "cut", "ravi")
	if err != nil || b.Status != domain.BookingRequested {
		t.Fatalf("status = %v, err = %v", b, err)
	}
}

func TestBook_PaymentsOffNeverRequiresPayment(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.repo.noShows = 5 // the worst case: the doc says "require deposit"
	b, err := s.book(at(10, 0), "+911", "", "cut", "ravi")
	if err != nil {
		t.Fatalf("booking must work with payments off: %v", err)
	}
	if b.Status != domain.BookingRequested {
		t.Errorf("status = %s; with payments off the owner approves instead of a deposit", b.Status)
	}
}

// ── Several providers and shared chairs ─────────────────────────────────────

func TestSlots_AnyAvailableShowsATimeOnce(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"), staffDef("suresh"), staffDef("anil"))
	count := map[int64]int{}
	for _, sl := range s.slots("cut", "") {
		count[sl.Start.Unix()]++
	}
	for ts, n := range count {
		if n != 1 {
			t.Fatalf("time %d appears %d times", ts, n)
		}
	}
	if len(count) == 0 {
		t.Fatal("no slots")
	}
}

func TestSlots_AnyAvailableStillOfferedWhenOneProviderBusy(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"), staffDef("suresh"))
	s.book(at(10, 0), "+911", "", "cut", "ravi")
	if !hasStart(s.slots("cut", ""), at(10, 0)) {
		t.Error("10:00 should show: Suresh is free")
	}
	if hasStart(s.slots("cut", "ravi"), at(10, 0)) {
		t.Error("10:00 should not show for Ravi himself")
	}
}

func TestBook_AnyAvailableGoesToProviderWithFewestBookings(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"), staffDef("suresh"))
	s.book(at(9, 0), "+91a", "", "cut", "ravi")
	s.book(at(9, 30), "+91b", "", "cut", "ravi")
	b, err := s.book(at(14, 0), "+91c", "", "cut", "")
	if err != nil {
		t.Fatal(err)
	}
	if *b.ResourceID != "suresh" || !b.AnyResource {
		t.Errorf("assigned %s (any=%v), want suresh", *b.ResourceID, b.AnyResource)
	}
}

func TestBook_SameTimeDifferentProvidersBothAllowed(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"), staffDef("suresh"))
	if _, err := s.book(at(16, 30), "+911", "", "cut", "ravi"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.book(at(16, 30), "+912", "", "cut", "suresh"); err != nil {
		t.Errorf("Ravi at 4:30 must not block Suresh at 4:30: %v", err)
	}
}

func chairDefs(n int) []domain.BookingResource {
	var out []domain.BookingResource
	for i := 1; i <= n; i++ {
		out = append(out, domain.BookingResource{ID: fmt.Sprintf("chair%d", i), ShopID: "shop_1", Name: "Chair", Active: true, Type: "CHAIR"})
	}
	return out
}

func chairShop(nChairs int) *rulesShop {
	cut := svcDef("cut", 30)
	cut.RequiredResourceType = "CHAIR"
	res := []domain.BookingResource{staffDef("ravi"), staffDef("suresh"), staffDef("anil")}
	return newRulesShop([]domain.BookingService{cut}, append(res, chairDefs(nChairs)...)...)
}

func TestBook_ThreeProvidersTwoChairs_ThirdBookingRefused(t *testing.T) {
	s := chairShop(2)
	for i, p := range []string{"ravi", "suresh"} {
		b, err := s.book(at(11, 0), fmt.Sprintf("+91%d", i), "", "cut", p)
		if err != nil {
			t.Fatalf("booking %d: %v", i, err)
		}
		if b.EquipmentID == nil {
			t.Fatal("no chair reserved")
		}
	}
	if s.repo.bookings[0].EquipmentID == s.repo.bookings[1].EquipmentID || *s.repo.bookings[0].EquipmentID == *s.repo.bookings[1].EquipmentID {
		t.Error("two bookings share one chair")
	}
	_, err := s.book(at(11, 0), "+919", "", "cut", "anil")
	if !errors.Is(err, ErrSlotTaken) {
		t.Fatalf("third provider err = %v, want slot taken (no chair left)", err)
	}
}

func TestSlots_NoFreeChairMeansNoSlot(t *testing.T) {
	s := chairShop(2)
	s.book(at(11, 0), "+911", "", "cut", "ravi")
	s.book(at(11, 0), "+912", "", "cut", "suresh")
	if hasStart(s.slots("cut", ""), at(11, 0)) {
		t.Error("11:00 offered although both chairs are taken")
	}
	if !hasStart(s.slots("cut", ""), at(12, 0)) {
		t.Error("12:00 should be offered")
	}
}

func TestSlots_ChairsAreNeverOfferedAsProviders(t *testing.T) {
	s := chairShop(2)
	for _, sl := range s.slots("cut", "") {
		if len(sl.ResourceID) >= 5 && sl.ResourceID[:5] == "chair" {
			t.Fatalf("a chair was offered as a provider: %s", sl.ResourceID)
		}
	}
}

func TestBook_ProviderNotQualifiedIsNeverOffered(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30), svcDef("colour", 60)}, staffDef("ravi"), staffDef("suresh"))
	s.svc.resources[0].ServiceIDs = []string{"cut"} // Ravi cannot colour
	for _, sl := range s.slots("colour", "") {
		if sl.ResourceID == "ravi" {
			t.Fatal("Ravi offered for a service he cannot do")
		}
	}
	if _, err := s.book(at(10, 0), "+911", "", "colour", "ravi"); !errors.Is(err, ErrNoResource) {
		t.Errorf("err = %v, want no resource", err)
	}
}

func TestBook_PerProviderPrice(t *testing.T) {
	cut := svcDef("cut", 30)
	cut.PriceDisplayAmountMinor = 50000
	s := newRulesShop([]domain.BookingService{cut}, staffDef("senior"), staffDef("junior"))
	s.svc.prices["senior|cut"] = domain.ProviderPrice{ResourceID: "senior", ServiceID: "cut", PriceAmountMinor: 60000}
	s.svc.prices["junior|cut"] = domain.ProviderPrice{ResourceID: "junior", ServiceID: "cut", PriceAmountMinor: 40000}
	a, _ := s.book(at(10, 0), "+911", "", "cut", "senior")
	b, _ := s.book(at(10, 0), "+912", "", "cut", "junior")
	if a.PriceDisplayAmountMinor != 60000 || b.PriceDisplayAmountMinor != 40000 {
		t.Errorf("prices = %d / %d, want 60000 / 40000", a.PriceDisplayAmountMinor, b.PriceDisplayAmountMinor)
	}
}

// ── LOW_PRIORITY gaps ───────────────────────────────────────────────────────

func TestSlots_LowPriorityMarksStartsThatLeaveATooShortGap(t *testing.T) {
	// Shortest service is 30 min. A booking 09:00-10:00 leaves free time from
	// 10:00. Starting a 30-min service at 10:15 would leave a 15-min hole.
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.book(at(9, 0), "+911", "", "cut", "ravi")
	s.repo.bookings[0].EndAt = ptr(at(10, 0))
	s.cfg["slot.lowPriorityShowBelow"] = 1000 // show them so they can be inspected
	slots := s.slots("cut", "ravi")
	low := map[int64]bool{}
	for _, sl := range slots {
		low[sl.Start.Unix()] = sl.LowPriority
	}
	if low[at(10, 0).Unix()] {
		t.Error("10:00 hugs the booking and must be normal")
	}
	if !low[at(10, 15).Unix()] {
		t.Error("10:15 leaves a 15-minute hole and must be LOW_PRIORITY")
	}
	if low[at(10, 30).Unix()] {
		t.Error("10:30 leaves a 30-minute gap and must be normal")
	}
}

func TestSlots_LowPriorityHiddenUnlessFewSlotsRemain(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.book(at(9, 0), "+911", "", "cut", "ravi")
	s.repo.bookings[0].EndAt = ptr(at(10, 0))
	s.cfg["slot.lowPriorityShowBelow"] = 3
	if hasStart(s.slots("cut", "ravi"), at(10, 15)) {
		t.Error("with many normal slots the low-priority start must stay hidden")
	}
	// Leave only a handful of normal starts: fewer than 3 remain → low ones show.
	s.repo.bookings = append(s.repo.bookings, &domain.Booking{ID: "tail", ShopID: "shop_1", ResourceID: sptr("ravi"), Status: domain.BookingConfirmed, StartAt: ptr(at(11, 15)), EndAt: ptr(at(21, 0))})
	got := s.slots("cut", "ravi")
	if !hasStart(got, at(10, 15)) {
		t.Errorf("few slots remain, so the low-priority 10:15 must show: %v", got)
	}
	flagged := false
	for _, sl := range got {
		if sl.Start.Equal(at(10, 15)) {
			flagged = sl.LowPriority
		}
	}
	if !flagged {
		t.Error("10:15 should be flagged low priority")
	}
}

func TestSlots_LowPriorityRuleCanBeTurnedOff(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	s.cfg["slot.lowPriorityEnabled"] = false
	s.cfg["slot.lowPriorityShowBelow"] = 3
	for _, sl := range s.slots("cut", "ravi") {
		if sl.LowPriority {
			t.Fatal("rule is off but a slot is flagged")
		}
	}
}

// ── Version check ───────────────────────────────────────────────────────────

func TestTransition_StaleVersionRejected(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b, _ := s.book(at(10, 0), "+911", "", "cut", "ravi")
	readVersion := b.Version
	// A second staff member changes the booking first.
	if _, err := s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingCheckedIn, domain.ActorSeller, "checkin", ""); err != nil {
		t.Fatal(err)
	}
	// This one still holds the version it read (0).
	ctx := WithExpectedVersion(context.Background(), readVersion)
	_, err := s.uc.Transition(ctx, b.ID, "shop_1", domain.BookingInService, domain.ActorSeller, "start", "")
	if !errors.Is(err, ErrStaleBooking) {
		t.Fatalf("err = %v, want stale", err)
	}
}

func TestTransition_RepositoryStaleWriteReported(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b, _ := s.book(at(10, 0), "+911", "", "cut", "ravi")
	s.uc.bookings = &staleOnWrite{rulesRepo: s.repo}
	_, err := s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingCheckedIn, domain.ActorSeller, "checkin", "")
	if !errors.Is(err, ErrStaleBooking) {
		t.Fatalf("err = %v, want stale", err)
	}
}

type staleOnWrite struct{ *rulesRepo }

func (staleOnWrite) UpdateBookingStatus(context.Context, *domain.Booking, *domain.BookingEvent) error {
	return repointerfaces.ErrBookingStale{}
}

func TestTransition_EveryChangeBumpsVersion(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b, _ := s.book(at(10, 0), "+911", "", "cut", "ravi")
	s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingCheckedIn, domain.ActorSeller, "checkin", "")
	got, _ := s.repo.GetBookingByID(context.Background(), b.ID)
	if got.Version != 1 {
		t.Errorf("version = %d, want 1", got.Version)
	}
}

func TestTransition_RefusesIllegalMove(t *testing.T) {
	s := newRulesShop([]domain.BookingService{svcDef("cut", 30)}, staffDef("ravi"))
	b, _ := s.book(at(10, 0), "+911", "", "cut", "ravi")
	if _, err := s.uc.Transition(context.Background(), b.ID, "shop_1", domain.BookingCompleted, domain.ActorSeller, "done", ""); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("CONFIRMED -> COMPLETED err = %v, want invalid", err)
	}
}

func ptr(t time.Time) *time.Time { return &t }
func sptr(s string) *string      { return &s }
func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
