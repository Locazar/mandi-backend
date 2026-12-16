package usecase

import (
	"context"
	"testing"

	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingaccess"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

type enabledConfig struct {
	ucinterfaces.BookingConfigUseCase
}

func (enabledConfig) Resolve(context.Context, ucinterfaces.ConfigScope) (svcbooking.ResolvedConfig, error) {
	return svcbooking.ResolvedConfig{"booking.enabled": true, "slot.stepMin": 15}, nil
}
func (enabledConfig) ResolveMany(_ context.Context, scopes []ucinterfaces.ConfigScope) (map[ucinterfaces.ConfigScope]svcbooking.ResolvedConfig, error) {
	out := map[ucinterfaces.ConfigScope]svcbooking.ResolvedConfig{}
	for _, s := range scopes {
		out[s] = svcbooking.ResolvedConfig{"booking.enabled": true}
	}
	return out, nil
}

// With no database the store allows everything (tests and tools that build the
// use cases bare keep working); the gate must then change nothing.
func TestAccessGate_NoDatabaseChangesNothing(t *testing.T) {
	g := NewAccessGatedConfig(enabledConfig{}, bookingaccess.New(nil))
	cfg, err := g.Resolve(context.Background(), ucinterfaces.ConfigScope{ShopID: "shop_1"})
	if err != nil || !cfg.Bool("booking.enabled") {
		t.Fatalf("cfg=%v err=%v", cfg, err)
	}
	if cfg.Int("slot.stepMin") != 15 {
		t.Errorf("other settings must pass through untouched")
	}
}

func TestAccessGate_ScopeWithoutShopIsNeverGated(t *testing.T) {
	g := NewAccessGatedConfig(enabledConfig{}, &bookingaccess.Store{})
	cfg, _ := g.Resolve(context.Background(), ucinterfaces.ConfigScope{})
	if !cfg.Bool("booking.enabled") {
		t.Error("a platform/category scope has no shop and must not be gated")
	}
}
