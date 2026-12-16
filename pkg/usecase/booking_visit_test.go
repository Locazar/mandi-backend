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

// ── Fakes: embed the interface, override only what these flows use.

type visitFakeBookings struct {
	repointerfaces.BookingRepository
	byID      map[string]*domain.Booking
	created   []*domain.Booking
	visits    map[string]*domain.BookingVisit
	feedback  map[string]*domain.BookingFeedback
	assignErr error
	assigned  string
}

func newVisitFakeBookings(bs ...*domain.Booking) *visitFakeBookings {
	f := &visitFakeBookings{byID: map[string]*domain.Booking{}, visits: map[string]*domain.BookingVisit{}, feedback: map[string]*domain.BookingFeedback{}}
	for _, b := range bs {
		f.byID[b.ID] = b
	}
	return f
}

func (f *visitFakeBookings) CountInServiceByResource(_ context.Context, resourceID, excludeID string) (int64, error) {
	var n int64
	for _, b := range f.byID {
		if b.ID != excludeID && b.Status == domain.BookingInService && b.ResourceID != nil && *b.ResourceID == resourceID {
			n++
		}
	}
	return n, nil
}

func (f *visitFakeBookings) GetBookingByID(_ context.Context, id string) (*domain.Booking, error) {
	if b, ok := f.byID[id]; ok {
		return b, nil
	}
	return nil, errors.New("record not found")
}
func (f *visitFakeBookings) GetBookingByCode(_ context.Context, code string) (*domain.Booking, error) {
	for _, b := range f.byID {
		if b.Code == code {
			return b, nil
		}
	}
	return nil, errors.New("record not found")
}
func (f *visitFakeBookings) CodeExists(context.Context, string) (bool, error) { return false, nil }
func (f *visitFakeBookings) CreateBooking(_ context.Context, b *domain.Booking) error {
	b.ID = "bkg_new"
	f.created = append(f.created, b)
	return nil
}
func (f *visitFakeBookings) AppendEvent(context.Context, *domain.BookingEvent) error { return nil }
func (f *visitFakeBookings) UpdateBookingResource(_ context.Context, _ string, rid string, _ *domain.BookingEvent) error {
	if f.assignErr != nil {
		return f.assignErr
	}
	f.assigned = rid
	return nil
}
func (f *visitFakeBookings) GetVisit(_ context.Context, id string) (*domain.BookingVisit, error) {
	return f.visits[id], nil
}
func (f *visitFakeBookings) UpsertVisit(_ context.Context, v *domain.BookingVisit) error {
	f.visits[v.BookingID] = v
	return nil
}
func (f *visitFakeBookings) GetFeedback(_ context.Context, id string) (*domain.BookingFeedback, error) {
	return f.feedback[id], nil
}
func (f *visitFakeBookings) CreateFeedback(_ context.Context, fb *domain.BookingFeedback) error {
	if _, ok := f.feedback[fb.BookingID]; ok {
		return repointerfaces.ErrBookingDuplicate{}
	}
	f.feedback[fb.BookingID] = fb
	return nil
}

type visitFakeServices struct {
	repointerfaces.BookingServiceRepository
	resources []domain.BookingResource
}

func (s visitFakeServices) ListResourcesByShop(context.Context, string, bool) ([]domain.BookingResource, error) {
	return s.resources, nil
}
func (s visitFakeServices) GetResource(_ context.Context, id string) (*domain.BookingResource, error) {
	for i := range s.resources {
		if s.resources[i].ID == id {
			return &s.resources[i], nil
		}
	}
	return nil, errors.New("record not found")
}
func (visitFakeServices) GetService(context.Context, string) (*domain.BookingService, error) {
	return nil, errors.New("record not found")
}
func (visitFakeServices) GetShopName(context.Context, string) (string, error) {
	return "Raju Salon", nil
}

type visitFakeConfig struct {
	ucinterfaces.BookingConfigUseCase
}

func (visitFakeConfig) Resolve(context.Context, ucinterfaces.ConfigScope) (svcbooking.ResolvedConfig, error) {
	return svcbooking.ResolvedConfig{"booking.enabled": true, "booking.timezone": "Asia/Kolkata"}, nil
}

var visitNow = time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC) // 11:30 IST

func newVisitUC(b *visitFakeBookings, res ...domain.BookingResource) *bookingUseCase {
	return &bookingUseCase{
		bookings: b,
		services: visitFakeServices{resources: res},
		config:   visitFakeConfig{},
		clock:    svcbooking.FixedClock{T: visitNow},
	}
}

func staff(id, shop, name string) domain.BookingResource {
	return domain.BookingResource{ID: id, ShopID: shop, Name: name, Active: true}
}

// ── Walk-in ──────────────────────────────────────────────────────────────────

func TestStartWalkIn_HoldsNoSlotAndDefaultsName(t *testing.T) {
	repo := newVisitFakeBookings()
	uc := newVisitUC(repo, staff("bres_a", "shop_1", "Aman"))

	b, err := uc.StartWalkIn(context.Background(), ucinterfaces.StartWalkInInput{ShopID: "shop_1", Name: "   "})
	if err != nil {
		t.Fatalf("StartWalkIn: %v", err)
	}
	if b.CustomerName != "Walk-in" {
		t.Errorf("name = %q, want Walk-in", b.CustomerName)
	}
	if b.StartAt != nil || b.EndAt != nil {
		t.Errorf("walk-in must not hold a slot: start=%v end=%v", b.StartAt, b.EndAt)
	}
	if b.Status != domain.BookingInService || b.Source != domain.BookingSourceWalkIn {
		t.Errorf("status/source = %s/%s", b.Status, b.Source)
	}
	if b.ActualStart == nil || !b.ActualStart.Equal(visitNow) {
		t.Errorf("actual_start = %v, want now", b.ActualStart)
	}
	if b.QueueDate == nil || b.QueueDate.Format("2006-01-02") != "2026-12-14" {
		t.Errorf("queue_date = %v, want shop-local today", b.QueueDate)
	}
	if b.ServiceIDs == nil {
		t.Errorf("service_ids must be a non-nil array (NOT NULL column)")
	}
	if b.ResourceID == nil || *b.ResourceID != "bres_a" {
		t.Errorf("single provider should be auto-assigned, got %v", b.ResourceID)
	}
}

// Queue=true: the walk-in waits (checked in) instead of being served.
func TestStartWalkIn_QueueAddsWaitingNotInService(t *testing.T) {
	repo := newVisitFakeBookings()
	uc := newVisitUC(repo, staff("bres_a", "shop_1", "Aman"))

	b, err := uc.StartWalkIn(context.Background(), ucinterfaces.StartWalkInInput{ShopID: "shop_1", Name: "Ravi", Queue: true})
	if err != nil {
		t.Fatalf("StartWalkIn: %v", err)
	}
	if b.Status != domain.BookingCheckedIn {
		t.Errorf("status = %s, want CHECKED_IN (waiting)", b.Status)
	}
	if b.ActualStart != nil {
		t.Errorf("a queued walk-in has not started: actual_start = %v", b.ActualStart)
	}
	if b.CheckInAt == nil || b.StartAt != nil || b.EndAt != nil {
		t.Errorf("queued walk-in: check-in set, no slot (check_in=%v start=%v end=%v)", b.CheckInAt, b.StartAt, b.EndAt)
	}
	if b.QueueDate == nil || b.Source != domain.BookingSourceWalkIn {
		t.Errorf("queue date / source wrong: %v %s", b.QueueDate, b.Source)
	}
}

func TestStartWalkIn_ProviderRules(t *testing.T) {
	two := []domain.BookingResource{staff("bres_a", "shop_1", "Aman"), staff("bres_b", "shop_1", "Neha")}

	uc := newVisitUC(newVisitFakeBookings(), two...)
	b, err := uc.StartWalkIn(context.Background(), ucinterfaces.StartWalkInInput{ShopID: "shop_1"})
	if err != nil || b.ResourceID != nil {
		t.Fatalf("several providers and none chosen should leave it unassigned: %v %v", b, err)
	}

	b, err = uc.StartWalkIn(context.Background(), ucinterfaces.StartWalkInInput{ShopID: "shop_1", ResourceID: "bres_b", Name: "Ravi"})
	if err != nil || b.ResourceID == nil || *b.ResourceID != "bres_b" || b.CustomerName != "Ravi" {
		t.Fatalf("chosen provider: %+v %v", b, err)
	}

	other := newVisitUC(newVisitFakeBookings(), staff("bres_x", "shop_2", "Other"))
	if _, err := other.StartWalkIn(context.Background(), ucinterfaces.StartWalkInInput{ShopID: "shop_1", ResourceID: "bres_x"}); !errors.Is(err, ErrNoResource) {
		t.Fatalf("another shop's provider must be rejected, got %v", err)
	}
}

// ── Assign provider ──────────────────────────────────────────────────────────

func TestAssignResource(t *testing.T) {
	b := &domain.Booking{ID: "bkg_1", ShopID: "shop_1", Status: domain.BookingConfirmed}
	repo := newVisitFakeBookings(b)
	uc := newVisitUC(repo, staff("bres_a", "shop_1", "Aman"))

	got, err := uc.AssignResource(context.Background(), "shop_1", "bkg_1", "bres_a")
	if err != nil || got.ResourceID == nil || *got.ResourceID != "bres_a" || repo.assigned != "bres_a" {
		t.Fatalf("assign: %+v %v", got, err)
	}
	if _, err := uc.AssignResource(context.Background(), "shop_2", "bkg_1", "bres_a"); !errors.Is(err, ErrBookingForbidden) {
		t.Fatalf("cross-shop assign must be forbidden, got %v", err)
	}

	repo.assignErr = repointerfaces.ErrBookingOverlap{}
	b.ResourceID = nil
	if _, err := uc.AssignResource(context.Background(), "shop_1", "bkg_1", "bres_a"); !errors.Is(err, ErrSlotTaken) {
		t.Fatalf("overlap should map to ErrSlotTaken, got %v", err)
	}

	b.Status = domain.BookingCompleted
	if _, err := uc.AssignResource(context.Background(), "shop_1", "bkg_1", "bres_a"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("finished booking cannot change provider, got %v", err)
	}
}

// ── Visit ────────────────────────────────────────────────────────────────────

func TestSaveVisit(t *testing.T) {
	done := &domain.Booking{ID: "bkg_1", ShopID: "shop_1", Status: domain.BookingCompleted}
	live := &domain.Booking{ID: "bkg_2", ShopID: "shop_1", Status: domain.BookingInService}
	repo := newVisitFakeBookings(done, live)
	uc := newVisitUC(repo)
	ctx := context.Background()

	v, err := uc.SaveVisit(ctx, "shop_1", "bkg_1", ucinterfaces.SaveVisitInput{
		Lines:         []domain.VisitLine{{Name: " Haircut ", AmountMinor: 30000}, {Name: "Beard", AmountMinor: 15000}},
		DiscountMinor: 5000,
		PaymentMethod: "upi",
	})
	if err != nil {
		t.Fatalf("SaveVisit: %v", err)
	}
	if v.TotalMinor != 40000 || v.PaymentMethod == nil || *v.PaymentMethod != "UPI" {
		t.Errorf("total=%d method=%v", v.TotalMinor, v.PaymentMethod)
	}

	// Everything optional: an empty visit is fine (no payment recorded).
	if v, err := uc.SaveVisit(ctx, "shop_1", "bkg_1", ucinterfaces.SaveVisitInput{}); err != nil || v.PaymentMethod != nil || v.TotalMinor != 0 {
		t.Fatalf("empty visit: %+v %v", v, err)
	}

	cases := map[string]ucinterfaces.SaveVisitInput{
		"discount over bill": {Lines: []domain.VisitLine{{Name: "A", AmountMinor: 100}}, DiscountMinor: 200},
		"negative amount":    {Lines: []domain.VisitLine{{Name: "A", AmountMinor: -1}}},
		"blank item name":    {Lines: []domain.VisitLine{{Name: " ", AmountMinor: 1}}},
		"bad method":         {PaymentMethod: "CHEQUE"},
		"bad rebook":         {RebookAfterDays: 400},
	}
	for name, in := range cases {
		if _, err := uc.SaveVisit(ctx, "shop_1", "bkg_1", in); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: want ErrInvalidInput, got %v", name, err)
		}
	}
	if _, err := uc.SaveVisit(ctx, "shop_1", "bkg_2", ucinterfaces.SaveVisitInput{}); !errors.Is(err, ErrNotCompleted) {
		t.Errorf("visit before done: want ErrNotCompleted, got %v", err)
	}
	if _, err := uc.SaveVisit(ctx, "shop_9", "bkg_1", ucinterfaces.SaveVisitInput{}); !errors.Is(err, ErrBookingForbidden) {
		t.Errorf("cross-shop visit: want ErrBookingForbidden, got %v", err)
	}
}

// ── Feedback ─────────────────────────────────────────────────────────────────

func TestFeedback(t *testing.T) {
	end := visitNow.Add(-time.Hour)
	rid := "bres_a"
	done := &domain.Booking{ID: "bkg_1", Code: "ABC1234", ShopID: "shop_1", Status: domain.BookingCompleted, ActualEnd: &end, ResourceID: &rid, CustomerName: "Walk-in"}
	live := &domain.Booking{ID: "bkg_2", Code: "LIVE123", ShopID: "shop_1", Status: domain.BookingInService}
	old := visitNow.Add(-40 * 24 * time.Hour)
	stale := &domain.Booking{ID: "bkg_3", Code: "OLD1234", ShopID: "shop_1", Status: domain.BookingCompleted, ActualEnd: &old}
	repo := newVisitFakeBookings(done, live, stale)
	uc := newVisitUC(repo, staff("bres_a", "shop_1", "Aman"))
	ctx := context.Background()

	p, err := uc.GetFeedbackPage(ctx, "ABC1234")
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if !p.Eligible || p.Submitted || p.ShopName != "Raju Salon" || p.ProviderName != "Aman" || p.CustomerName != "" {
		t.Errorf("page = %+v", p)
	}

	if _, err := uc.SubmitFeedback(ctx, "ABC1234", ucinterfaces.SubmitFeedbackInput{Rating: 6}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("rating 6: want ErrInvalidInput, got %v", err)
	}
	f, err := uc.SubmitFeedback(ctx, "ABC1234", ucinterfaces.SubmitFeedbackInput{Rating: 5, Tags: []string{"On time", "On time", " "}, Comment: " Great "})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if len(f.Tags) != 1 || f.Comment != "Great" || f.ResourceID == nil || *f.ResourceID != "bres_a" {
		t.Errorf("feedback = %+v", f)
	}
	if _, err := uc.SubmitFeedback(ctx, "ABC1234", ucinterfaces.SubmitFeedbackInput{Rating: 4}); !errors.Is(err, ErrFeedbackExists) {
		t.Errorf("second submit: want ErrFeedbackExists, got %v", err)
	}
	if p, _ := uc.GetFeedbackPage(ctx, "ABC1234"); !p.Submitted || p.Eligible || p.Rating != 5 {
		t.Errorf("after submit page = %+v", p)
	}
	if _, err := uc.SubmitFeedback(ctx, "LIVE123", ucinterfaces.SubmitFeedbackInput{Rating: 5}); !errors.Is(err, ErrNotCompleted) {
		t.Errorf("before done: want ErrNotCompleted, got %v", err)
	}
	if _, err := uc.SubmitFeedback(ctx, "OLD1234", ucinterfaces.SubmitFeedbackInput{Rating: 5}); !errors.Is(err, ErrFeedbackClosed) {
		t.Errorf("after window: want ErrFeedbackClosed, got %v", err)
	}
}
