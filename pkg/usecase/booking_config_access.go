package usecase

import (
	"context"

	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingaccess"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// accessGatedConfig wraps the booking config so that a shop the admin has not
// enabled booking for always resolves with booking.enabled = false. Every
// customer-facing path already refuses a shop whose booking is off (slots,
// booking, the shop's config, the "Book" buttons), so gating here switches all
// of them off in one place without touching each one.
//
// Seller-only counter work (walk-ins) doesn't look at booking.enabled and keeps
// working, so a shop that is switched off can still finish its day.
type accessGatedConfig struct {
	ucinterfaces.BookingConfigUseCase
	access *bookingaccess.Store
}

// NewAccessGatedConfig wraps inner with the admin's per-shop on/off switch.
func NewAccessGatedConfig(inner ucinterfaces.BookingConfigUseCase, access *bookingaccess.Store) ucinterfaces.BookingConfigUseCase {
	return &accessGatedConfig{BookingConfigUseCase: inner, access: access}
}

func (g *accessGatedConfig) gate(ctx context.Context, scope ucinterfaces.ConfigScope, cfg svcbooking.ResolvedConfig) svcbooking.ResolvedConfig {
	if scope.ShopID == "" || g.access.Allowed(ctx, scope.ShopID) {
		return cfg
	}
	out := make(svcbooking.ResolvedConfig, len(cfg))
	for k, v := range cfg {
		out[k] = v
	}
	out["booking.enabled"] = false
	return out
}

func (g *accessGatedConfig) Resolve(ctx context.Context, scope ucinterfaces.ConfigScope) (svcbooking.ResolvedConfig, error) {
	cfg, err := g.BookingConfigUseCase.Resolve(ctx, scope)
	if err != nil {
		return nil, err
	}
	return g.gate(ctx, scope, cfg), nil
}

func (g *accessGatedConfig) ResolveMany(ctx context.Context, scopes []ucinterfaces.ConfigScope) (map[ucinterfaces.ConfigScope]svcbooking.ResolvedConfig, error) {
	m, err := g.BookingConfigUseCase.ResolveMany(ctx, scopes)
	if err != nil {
		return nil, err
	}
	for scope, cfg := range m {
		m[scope] = g.gate(ctx, scope, cfg)
	}
	return m, nil
}

// NewBookingConfigUseCaseWithAccess is the booking config as the running app
// uses it: the stored overrides, gated by the admin's per-shop on/off switch.
func NewBookingConfigUseCaseWithAccess(repo repointerfaces.BookingConfigRepository, access *bookingaccess.Store) ucinterfaces.BookingConfigUseCase {
	return NewAccessGatedConfig(NewBookingConfigUseCase(repo), access)
}
