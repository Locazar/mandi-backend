package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
)

// historyBookings extends the visit fake with a canned customer history.
type historyBookings struct {
	*visitFakeBookings
	stats *repointerfaces.CustomerVisitStats
	err   error
	got   struct {
		shop, phone, exclude string
		customer             *string
	}
}

func (h *historyBookings) CustomerVisitHistory(_ context.Context, shopID string, customerID *string, phone, exclude string, _ int) (*repointerfaces.CustomerVisitStats, error) {
	h.got.shop, h.got.customer, h.got.phone, h.got.exclude = shopID, customerID, phone, exclude
	return h.stats, h.err
}

type namedServices struct{ visitFakeServices }

func (namedServices) GetService(_ context.Context, id string) (*domain.BookingService, error) {
	if id == "svc_polish" {
		return &domain.BookingService{ID: id, Name: "Wood polishing"}, nil
	}
	return nil, errors.New("record not found")
}

func historyUC(h *historyBookings) *bookingUseCase {
	uc := newVisitUC(h.visitFakeBookings)
	uc.bookings = h
	uc.services = namedServices{}
	return uc
}

func TestCustomerHistory(t *testing.T) {
	created := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	first := time.Date(2026, 8, 3, 9, 0, 0, 0, time.UTC)
	cust := "usr_1"
	b := &domain.Booking{ID: "bkg_1", ShopID: "shop_1", CustomerID: &cust, CustomerPhone: "9876543210", CreatedAt: created}

	t.Run("counts this visit, finds the earliest booking, names services", func(t *testing.T) {
		h := &historyBookings{
			visitFakeBookings: newVisitFakeBookings(b),
			stats: &repointerfaces.CustomerVisitStats{
				Completed: 3,
				FirstSeen: &first,
				Recent: []repointerfaces.PastVisitRow{
					{BookingID: "a", ServiceIDs: []string{"svc_polish"}, At: created.AddDate(0, 0, -20), PriceMinor: 40000},
					{BookingID: "b", ServiceIDs: []string{"svc_gone"}, At: created.AddDate(0, 0, -40), PriceMinor: 0},
					{BookingID: "c", At: created.AddDate(0, 0, -60)},
				},
			},
		}
		got, err := historyUC(h).CustomerHistory(context.Background(), "shop_1", "bkg_1")
		if err != nil {
			t.Fatalf("CustomerHistory: %v", err)
		}
		if got.VisitNumber != 4 {
			t.Errorf("VisitNumber = %d, want 4", got.VisitNumber)
		}
		if got.CustomerSince == nil || !got.CustomerSince.Equal(first) {
			t.Errorf("CustomerSince = %v, want %v", got.CustomerSince, first)
		}
		if len(got.PastVisits) != 3 || got.PastVisits[0].ServiceName != "Wood polishing" ||
			got.PastVisits[0].PriceMinor != 40000 || got.PastVisits[1].ServiceName != "" || got.PastVisits[2].ServiceName != "" {
			t.Errorf("PastVisits = %+v", got.PastVisits)
		}
		if h.got.shop != "shop_1" || h.got.exclude != "bkg_1" || h.got.phone != "9876543210" || h.got.customer == nil || *h.got.customer != "usr_1" {
			t.Errorf("repo called with %+v", h.got)
		}
	})

	t.Run("first visit: empty history, customer since is this booking", func(t *testing.T) {
		h := &historyBookings{visitFakeBookings: newVisitFakeBookings(b), stats: &repointerfaces.CustomerVisitStats{}}
		got, err := historyUC(h).CustomerHistory(context.Background(), "shop_1", "bkg_1")
		if err != nil {
			t.Fatal(err)
		}
		if got.VisitNumber != 1 || got.PastVisits == nil || len(got.PastVisits) != 0 ||
			got.CustomerSince == nil || !got.CustomerSince.Equal(created) {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("another shop's booking is forbidden", func(t *testing.T) {
		h := &historyBookings{visitFakeBookings: newVisitFakeBookings(b), stats: &repointerfaces.CustomerVisitStats{}}
		if _, err := historyUC(h).CustomerHistory(context.Background(), "shop_2", "bkg_1"); !errors.Is(err, ErrBookingForbidden) {
			t.Errorf("err = %v, want ErrBookingForbidden", err)
		}
	})

	t.Run("repository errors surface", func(t *testing.T) {
		boom := errors.New("db down")
		h := &historyBookings{visitFakeBookings: newVisitFakeBookings(b), err: boom}
		if _, err := historyUC(h).CustomerHistory(context.Background(), "shop_1", "bkg_1"); !errors.Is(err, boom) {
			t.Errorf("err = %v, want %v", err, boom)
		}
	})
}
