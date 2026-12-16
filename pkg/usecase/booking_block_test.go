package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/gorm"
)

// blockFakeBookings adds an in-memory block store to the visit fake.
type blockFakeBookings struct {
	*visitFakeBookings
	blocks      []domain.BookingBlock
	activeCount int64
	listErr     error
}

func (f *blockFakeBookings) CreateBlock(_ context.Context, b *domain.BookingBlock) error {
	b.ID = "bblk_1"
	f.blocks = append(f.blocks, *b)
	return nil
}

func (f *blockFakeBookings) DeleteBlock(_ context.Context, shopID, id string) (bool, error) {
	for i, b := range f.blocks {
		if b.ID == id && b.ShopID == shopID {
			f.blocks = append(f.blocks[:i], f.blocks[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func (f *blockFakeBookings) ListBlocks(_ context.Context, shopID, resourceID string, from, to time.Time) ([]domain.BookingBlock, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []domain.BookingBlock
	for _, b := range f.blocks {
		if b.ShopID != shopID || !b.StartAt.Before(to) || !b.EndAt.After(from) {
			continue
		}
		if resourceID != "" && b.ResourceID != nil && *b.ResourceID != resourceID {
			continue
		}
		out = append(out, b)
	}
	return out, nil
}

func (f *blockFakeBookings) ListActiveByResource(context.Context, string, time.Time, time.Time) ([]domain.Booking, error) {
	return nil, nil
}

func (f *blockFakeBookings) CountActiveBookingsOverlapping(context.Context, string, time.Time, time.Time) (int64, error) {
	return f.activeCount, nil
}

// blockFakeServices makes one service and one staff member available.
type blockFakeServices struct{ visitFakeServices }

func (blockFakeServices) GetService(_ context.Context, id string) (*domain.BookingService, error) {
	return &domain.BookingService{ID: id, ShopID: "shop_1", Name: "Haircut", Active: true, MenuDurationMin: 30}, nil
}
func (blockFakeServices) GetCategoryIDBySubCategory(context.Context, string) (string, error) {
	return "", nil
}
func (blockFakeServices) ListAvailabilityRules(context.Context, string, string) ([]domain.AvailabilityRule, error) {
	return nil, nil
}
func (blockFakeServices) ListAvailabilityExceptions(context.Context, string, string, time.Time) ([]domain.AvailabilityException, error) {
	return nil, nil
}
func (blockFakeServices) GetShopHours(context.Context, string) (string, string, bool, error) {
	return "", "", false, nil
}
func (blockFakeServices) GetDurationStat(context.Context, string, string) (*domain.DurationStat, error) {
	return nil, errors.New("none")
}

func blockUC(f *blockFakeBookings) *bookingUseCase {
	uc := newVisitUC(f.visitFakeBookings, staff("bres_a", "shop_1", "Aman"))
	uc.bookings = f
	uc.services = blockFakeServices{visitFakeServices{resources: []domain.BookingResource{staff("bres_a", "shop_1", "Aman")}}}
	uc.config = blockFakeConfig{}
	return uc
}

type blockFakeConfig struct{ visitFakeConfig }

func (blockFakeConfig) Resolve(context.Context, ucinterfaces.ConfigScope) (svcbooking.ResolvedConfig, error) {
	return svcbooking.ResolvedConfig{
		"booking.enabled":               true,
		"booking.timezone":              "Asia/Kolkata",
		"booking.approvalMode":          "AUTO_CONFIRM",
		"duration.minSamples":           5,
		"duration.fallbackMultiplier":   1.0,
		"duration.predictionPercentile": 50,
		"slot.planningPercentile":       80,
		"slot.bufferMin":                0,
		"booking.minLeadMin":            0,
		"booking.maxAdvanceDays":        30,
		"customer.maxActivePerShop":     10,
		"availability.defaultOpen":      "09:00",
		"availability.defaultClose":     "21:00",
		"slot.stepMin":                  15,
	}, nil
}

func newBlockFake(bs ...*domain.Booking) *blockFakeBookings {
	return &blockFakeBookings{visitFakeBookings: newVisitFakeBookings(bs...)}
}

func TestCreateBlock(t *testing.T) {
	ctx := context.Background()
	start := visitNow.Add(2 * time.Hour)
	end := start.Add(time.Hour)

	t.Run("blocks the whole shop and trims the reason", func(t *testing.T) {
		f := newBlockFake()
		b, err := blockUC(f).CreateBlock(ctx, "shop_1", ucinterfaces.CreateBlockInput{Start: start, End: end, Reason: "  Supplier visit  "})
		if err != nil {
			t.Fatalf("CreateBlock: %v", err)
		}
		if b.ShopID != "shop_1" || b.ResourceID != nil || b.Reason != "Supplier visit" || len(f.blocks) != 1 {
			t.Errorf("block = %+v, stored %d", b, len(f.blocks))
		}
	})

	t.Run("one provider's block needs a provider of this shop", func(t *testing.T) {
		f := newBlockFake()
		uc := blockUC(f)
		b, err := uc.CreateBlock(ctx, "shop_1", ucinterfaces.CreateBlockInput{Start: start, End: end, ResourceID: "bres_a"})
		if err != nil || b.ResourceID == nil || *b.ResourceID != "bres_a" {
			t.Fatalf("own provider: %+v %v", b, err)
		}
		if _, err := uc.CreateBlock(ctx, "shop_2", ucinterfaces.CreateBlockInput{Start: start, End: end, ResourceID: "bres_a"}); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("another shop's provider: err = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("rejects bad ranges and long reasons", func(t *testing.T) {
		uc := blockUC(newBlockFake())
		cases := map[string]ucinterfaces.CreateBlockInput{
			"zero start":        {End: end},
			"end before start":  {Start: end, End: start},
			"empty range":       {Start: start, End: start},
			"longer than a day": {Start: start, End: start.Add(25 * time.Hour)},
			"already over":      {Start: visitNow.Add(-3 * time.Hour), End: visitNow.Add(-2 * time.Hour)},
			"reason too long":   {Start: start, End: end, Reason: strings.Repeat("x", 201)},
		}
		for name, in := range cases {
			if _, err := uc.CreateBlock(ctx, "shop_1", in); !errors.Is(err, ErrInvalidInput) {
				t.Errorf("%s: err = %v, want ErrInvalidInput", name, err)
			}
		}
	})

	t.Run("refused while live bookings are inside", func(t *testing.T) {
		f := newBlockFake()
		f.activeCount = 2
		if _, err := blockUC(f).CreateBlock(ctx, "shop_1", ucinterfaces.CreateBlockInput{Start: start, End: end}); !errors.Is(err, ErrBlockHasBookings) {
			t.Errorf("err = %v, want ErrBlockHasBookings", err)
		}
		if len(f.blocks) != 0 {
			t.Error("a block was stored despite the conflict")
		}
	})
}

func TestDeleteAndListBlocks(t *testing.T) {
	ctx := context.Background()
	f := newBlockFake()
	f.blocks = []domain.BookingBlock{{ID: "bblk_9", ShopID: "shop_1", StartAt: visitNow.Add(time.Hour), EndAt: visitNow.Add(2 * time.Hour)}}
	uc := blockUC(f)

	got, err := uc.ListBlocks(ctx, "shop_1", visitNow, visitNow.Add(24*time.Hour))
	if err != nil || len(got) != 1 {
		t.Fatalf("ListBlocks = %v, %v", got, err)
	}
	if err := uc.DeleteBlock(ctx, "shop_2", "bblk_9"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("other shop's delete: err = %v, want not found", err)
	}
	if err := uc.DeleteBlock(ctx, "shop_1", "bblk_9"); err != nil {
		t.Errorf("DeleteBlock: %v", err)
	}
	if len(f.blocks) != 0 {
		t.Error("block still stored")
	}
}

func TestCreateBookingRefusesBlockedTime(t *testing.T) {
	ctx := context.Background()
	start := visitNow.Add(2 * time.Hour)

	t.Run("inside a shop-wide block", func(t *testing.T) {
		f := newBlockFake()
		f.blocks = []domain.BookingBlock{{ID: "b1", ShopID: "shop_1", StartAt: start.Add(-time.Hour), EndAt: start.Add(time.Hour)}}
		_, err := blockUC(f).CreateBooking(ctx, ucinterfaces.CreateBookingInput{
			ShopID: "shop_1", ServiceIDs: []string{"svc_1"}, Start: start, Source: domain.BookingSource("APP"),
		})
		if !errors.Is(err, ErrTimeBlocked) {
			t.Fatalf("err = %v, want ErrTimeBlocked", err)
		}
		if len(f.created) != 0 {
			t.Error("a booking was created inside a block")
		}
	})

	t.Run("another provider's block does not stop this one", func(t *testing.T) {
		f := newBlockFake()
		other := "bres_other"
		f.blocks = []domain.BookingBlock{{ID: "b1", ShopID: "shop_1", ResourceID: &other, StartAt: start.Add(-time.Hour), EndAt: start.Add(time.Hour)}}
		_, err := blockUC(f).CreateBooking(ctx, ucinterfaces.CreateBookingInput{
			ShopID: "shop_1", ServiceIDs: []string{"svc_1"}, ResourceID: "bres_a", Start: start, Source: domain.BookingSource("APP"),
		})
		if err != nil {
			t.Fatalf("CreateBooking: %v", err)
		}
		if len(f.created) != 1 {
			t.Errorf("created %d bookings, want 1", len(f.created))
		}
	})

	t.Run("a block that ends exactly at the start is fine", func(t *testing.T) {
		f := newBlockFake()
		f.blocks = []domain.BookingBlock{{ID: "b1", ShopID: "shop_1", StartAt: start.Add(-time.Hour), EndAt: start}}
		if _, err := blockUC(f).CreateBooking(ctx, ucinterfaces.CreateBookingInput{
			ShopID: "shop_1", ServiceIDs: []string{"svc_1"}, Start: start, Source: domain.BookingSource("APP"),
		}); err != nil {
			t.Fatalf("CreateBooking: %v", err)
		}
	})
}

func TestSlotsAvoidBlocks(t *testing.T) {
	ctx := context.Background()
	f := newBlockFake()
	uc := blockUC(f)
	ist := time.FixedZone("IST", 5*3600+1800)
	day := time.Date(2026, 12, 15, 0, 0, 0, 0, ist)

	before, err := uc.AvailableSlots(ctx, "shop_1", []string{"svc_1"}, "", day)
	if err != nil || len(before) == 0 {
		t.Fatalf("slots before = %d, %v", len(before), err)
	}
	// Block 12:00–14:00 IST.
	f.blocks = []domain.BookingBlock{{
		ID: "b1", ShopID: "shop_1",
		StartAt: time.Date(2026, 12, 15, 12, 0, 0, 0, ist).UTC(),
		EndAt:   time.Date(2026, 12, 15, 14, 0, 0, 0, ist).UTC(),
	}}
	after, err := uc.AvailableSlots(ctx, "shop_1", []string{"svc_1"}, "", day)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) >= len(before) {
		t.Errorf("blocking 2h left %d of %d slots", len(after), len(before))
	}
	for _, s := range after {
		if s.Start.Before(f.blocks[0].EndAt) && s.End.After(f.blocks[0].StartAt) {
			t.Errorf("slot %v–%v overlaps the block", s.Start, s.End)
		}
	}
}

var _ = repointerfaces.ErrBookingOverlap{}
