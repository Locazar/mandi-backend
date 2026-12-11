package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	svcbooking "github.com/rohit221990/mandi-backend/pkg/service/booking"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// configCacheTTL bounds how long a resolved config may be served after an
// override write on another process (this process invalidates immediately on its
// own writes). Keeps a multi-instance deployment from serving stale config
// indefinitely.
const configCacheTTL = 60 * time.Second

type cacheEntry struct {
	cfg svcbooking.ResolvedConfig
	exp time.Time
}

type bookingConfigUseCase struct {
	repo repointerfaces.BookingConfigRepository

	mu    sync.RWMutex
	cache map[string]cacheEntry
}

func NewBookingConfigUseCase(repo repointerfaces.BookingConfigRepository) ucinterfaces.BookingConfigUseCase {
	return &bookingConfigUseCase{
		repo:  repo,
		cache: make(map[string]cacheEntry),
	}
}

func scopeKey(s ucinterfaces.ConfigScope) string {
	return s.CategoryID + "|" + s.ShopID + "|" + s.ServiceID + "|" + s.ResourceID
}

func (uc *bookingConfigUseCase) Resolve(ctx context.Context, scope ucinterfaces.ConfigScope) (svcbooking.ResolvedConfig, error) {
	key := scopeKey(scope)

	uc.mu.RLock()
	if cached, ok := uc.cache[key]; ok && time.Now().Before(cached.exp) {
		uc.mu.RUnlock()
		return cached.cfg, nil
	}
	uc.mu.RUnlock()

	// Build the refs we need, most-specific first.
	var refs []repointerfaces.ConfigOverrideRef
	if scope.ResourceID != "" {
		refs = append(refs, repointerfaces.ConfigOverrideRef{Level: domain.ConfigLevelResource, RefID: scope.ResourceID})
	}
	if scope.ServiceID != "" {
		refs = append(refs, repointerfaces.ConfigOverrideRef{Level: domain.ConfigLevelService, RefID: scope.ServiceID})
	}
	if scope.ShopID != "" {
		refs = append(refs, repointerfaces.ConfigOverrideRef{Level: domain.ConfigLevelShop, RefID: scope.ShopID})
	}
	if scope.CategoryID != "" {
		refs = append(refs, repointerfaces.ConfigOverrideRef{Level: domain.ConfigLevelCategory, RefID: scope.CategoryID})
	}
	refs = append(refs, repointerfaces.ConfigOverrideRef{Level: domain.ConfigLevelPlatform, RefID: ""})

	rows, err := uc.repo.GetOverrides(ctx, refs)
	if err != nil {
		return nil, err
	}

	// Index rows by (level, refID) so we can order them most-specific-first.
	byRef := make(map[string]svcbooking.OverrideSet, len(rows))
	for _, row := range rows {
		set := svcbooking.OverrideSet{}
		if len(row.Values) > 0 {
			if err := json.Unmarshal(row.Values, &set); err != nil {
				return nil, fmt.Errorf("decode override %s/%v: %w", row.Level, row.RefID, err)
			}
		}
		rk := string(row.Level) + "|" + derefStr(row.RefID)
		byRef[rk] = set
	}

	var layers []svcbooking.OverrideSet
	for _, ref := range refs {
		if set, ok := byRef[string(ref.Level)+"|"+ref.RefID]; ok {
			layers = append(layers, set)
		}
	}

	resolved := svcbooking.Resolve(layers)

	uc.mu.Lock()
	uc.cache[key] = cacheEntry{cfg: resolved, exp: time.Now().Add(configCacheTTL)}
	uc.mu.Unlock()
	return resolved, nil
}

func (uc *bookingConfigUseCase) SetOverride(ctx context.Context, level domain.ConfigLevel, refID string, values map[string]any, updatedBy string) error {
	set := svcbooking.OverrideSet(values)
	if err := svcbooking.ValidateSet(string(level), set); err != nil {
		return err
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return err
	}
	var refPtr *string
	if refID != "" {
		refPtr = &refID
	}
	ovr := domain.BookingConfigOverride{
		Level:     level,
		RefID:     refPtr,
		Values:    raw,
		UpdatedBy: updatedBy,
	}
	if err := uc.repo.UpsertOverride(ctx, ovr); err != nil {
		return err
	}
	// Invalidate the whole cache — any write at any level may affect any scope.
	uc.mu.Lock()
	uc.cache = make(map[string]cacheEntry)
	uc.mu.Unlock()
	return nil
}

func (uc *bookingConfigUseCase) SyncCatalog(ctx context.Context) error {
	defs := svcbooking.Catalog()
	keys := make([]domain.BookingConfigKey, 0, len(defs))
	for _, d := range defs {
		defVal, _ := json.Marshal(d.Default)
		var enumVal json.RawMessage
		if len(d.Enum) > 0 {
			enumVal, _ = json.Marshal(d.Enum)
		}
		keys = append(keys, domain.BookingConfigKey{
			Key:            d.Key,
			Type:           string(d.Type),
			DefaultValue:   defVal,
			MinValue:       d.Min,
			MaxValue:       d.Max,
			EnumValues:     enumVal,
			LevelsAllowed:  d.LevelsAllowed,
			SellerEditable: d.SellerEditable,
			Description:    d.Description,
		})
	}
	return uc.repo.UpsertConfigKeys(ctx, keys)
}

func (uc *bookingConfigUseCase) SellerEditableKeys() []svcbooking.ConfigKeyDef {
	var out []svcbooking.ConfigKeyDef
	for _, d := range svcbooking.Catalog() {
		if d.SellerEditable {
			out = append(out, d)
		}
	}
	return out
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
