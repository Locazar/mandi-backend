package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/gorm"
)

type bookingAdminUseCase struct {
	services repointerfaces.BookingServiceRepository
	bookings repointerfaces.BookingRepository
}

func NewBookingAdminUseCase(
	services repointerfaces.BookingServiceRepository,
	bookings repointerfaces.BookingRepository,
) ucinterfaces.BookingAdminUseCase {
	return &bookingAdminUseCase{services: services, bookings: bookings}
}

func (uc *bookingAdminUseCase) ShopIDForAdmin(ctx context.Context, adminID string) (string, error) {
	return uc.services.GetShopIDByAdminID(ctx, adminID)
}

func (uc *bookingAdminUseCase) ListServices(ctx context.Context, shopID string, activeOnly bool) ([]domain.BookingService, error) {
	return uc.services.ListServicesByShop(ctx, shopID, activeOnly)
}

func (uc *bookingAdminUseCase) ListActiveServicesByShops(ctx context.Context, shopIDs []string) ([]domain.BookingService, error) {
	return uc.services.ListActiveServicesByShops(ctx, shopIDs)
}

func (uc *bookingAdminUseCase) ListBookableSubCategories(ctx context.Context, shopID string) ([]ucinterfaces.BookableSubCategory, error) {
	subs, err := uc.services.ListShopSubCategories(ctx, shopID)
	if err != nil {
		return nil, err
	}
	services, err := uc.services.ListServicesByShop(ctx, shopID, false)
	if err != nil {
		return nil, err
	}
	bySubCat := make(map[string]domain.BookingService, len(services))
	for i := range services {
		bySubCat[services[i].SubCategoryID] = services[i]
	}

	out := make([]ucinterfaces.BookableSubCategory, 0, len(subs))
	for _, sc := range subs {
		row := ucinterfaces.BookableSubCategory{
			SubCategoryID:  sc.ID,
			Name:           sc.Name,
			ImageURL:       sc.ImageURL,
			CategoryID:     sc.CategoryID,
			CategoryName:   sc.CategoryName,
			DepartmentID:   sc.DepartmentID,
			DepartmentName: sc.DepartmentName,
		}
		if svc, ok := bySubCat[sc.ID]; ok {
			s := svc
			row.Enabled = svc.Active
			row.Service = &s
		}
		out = append(out, row)
	}
	return out, nil
}

func (uc *bookingAdminUseCase) EnableService(ctx context.Context, in ucinterfaces.EnableServiceInput) (*domain.BookingService, error) {
	if in.ShopID == "" || in.SubCategoryID == "" {
		return nil, fmt.Errorf("shop and sub-category are required")
	}
	if !in.Mode.Valid() {
		return nil, fmt.Errorf("invalid booking mode %q", in.Mode)
	}
	if in.Location == "" {
		in.Location = domain.LocationInShop
	}
	if in.SlotStepMin != nil {
		if err := ValidateSlotStep(*in.SlotStepMin); err != nil {
			return nil, err
		}
	}

	existing, err := uc.services.GetServiceByShopSubCategory(ctx, in.ShopID, in.SubCategoryID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if existing != nil && existing.ID != "" {
		existing.Name = in.Name
		existing.Mode = in.Mode
		existing.MenuDurationMin = in.MenuDurationMin
		existing.PriceDisplayAmountMinor = in.PriceMinor
		existing.Location = in.Location
		existing.Active = in.Active
		if in.SlotStepMin != nil {
			existing.SlotStepMin = *in.SlotStepMin
		}
		if in.AppointmentType != nil {
			existing.AppointmentType = *in.AppointmentType
		}
		if err := uc.services.UpdateService(ctx, existing); err != nil {
			return nil, err
		}
		return existing, nil
	}

	svc := &domain.BookingService{
		ShopID:                  in.ShopID,
		SubCategoryID:           in.SubCategoryID,
		Name:                    in.Name,
		Mode:                    in.Mode,
		MenuDurationMin:         in.MenuDurationMin,
		PriceDisplayAmountMinor: in.PriceMinor,
		PriceDisplayCurrency:    "INR",
		Location:                in.Location,
		Active:                  in.Active,
	}
	if in.SlotStepMin != nil {
		svc.SlotStepMin = *in.SlotStepMin
	}
	if in.AppointmentType != nil {
		svc.AppointmentType = *in.AppointmentType
	}
	if err := uc.services.CreateService(ctx, svc); err != nil {
		return nil, err
	}
	return svc, nil
}

func (uc *bookingAdminUseCase) ListResources(ctx context.Context, shopID string, activeOnly bool) ([]domain.BookingResource, error) {
	return uc.services.ListResourcesByShop(ctx, shopID, activeOnly)
}

func (uc *bookingAdminUseCase) UpsertResource(ctx context.Context, r *domain.BookingResource) error {
	if r.ID == "" {
		return uc.services.CreateResource(ctx, r)
	}
	return uc.services.UpdateResource(ctx, r)
}

func (uc *bookingAdminUseCase) UpsertAvailabilityRule(ctx context.Context, shopID string, rule *domain.AvailabilityRule) error {
	if err := uc.assertScopeOwnedByShop(ctx, shopID, rule.Scope, rule.RefID); err != nil {
		return err
	}
	return uc.services.UpsertAvailabilityRule(ctx, rule)
}

func (uc *bookingAdminUseCase) UpsertAvailabilityException(ctx context.Context, shopID string, exc *domain.AvailabilityException) error {
	if err := uc.assertScopeOwnedByShop(ctx, shopID, exc.Scope, exc.RefID); err != nil {
		return err
	}
	return uc.services.UpsertAvailabilityException(ctx, exc)
}

// assertScopeOwnedByShop ensures a SHOP-scoped ref is the caller's shop and a
// RESOURCE-scoped ref is one of the shop's resources (prevents cross-tenant
// availability writes).
func (uc *bookingAdminUseCase) assertScopeOwnedByShop(ctx context.Context, shopID, scope, refID string) error {
	switch scope {
	case "SHOP":
		if refID != shopID {
			return fmt.Errorf("availability scope does not belong to this shop")
		}
		return nil
	case "RESOURCE":
		resources, err := uc.services.ListResourcesByShop(ctx, shopID, false)
		if err != nil {
			return err
		}
		for _, r := range resources {
			if r.ID == refID {
				return nil
			}
		}
		return fmt.Errorf("resource does not belong to this shop")
	default:
		return fmt.Errorf("invalid availability scope %q", scope)
	}
}

func (uc *bookingAdminUseCase) ListShopBookings(ctx context.Context, shopID string, from, to time.Time) ([]domain.Booking, error) {
	return uc.bookings.ListBookingsByShopDate(ctx, shopID, from, to)
}

// Slot gap limits the seller may choose, in minutes.
const (
	minSlotStepMin = 5
	maxSlotStepMin = 240
)

// ValidateSlotStep accepts 0 (use the default) or 5–240 minutes.
func ValidateSlotStep(min int) error {
	if min == 0 || (min >= minSlotStepMin && min <= maxSlotStepMin) {
		return nil
	}
	return fmt.Errorf("slot gap must be between %d and %d minutes", minSlotStepMin, maxSlotStepMin)
}
