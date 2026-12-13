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

	refs := configRefs(scope)
	rows, err := uc.repo.GetOverrides(ctx, refs)
	if err != nil {
		return nil, err
	}
	byRef, err := indexOverrideRows(rows)
	if err != nil {
		return nil, err
	}

	resolved := svcbooking.Resolve(layersFor(refs, byRef))

	uc.mu.Lock()
	uc.cache[key] = cacheEntry{cfg: resolved, exp: time.Now().Add(configCacheTTL)}
	uc.mu.Unlock()
	return resolved, nil
}

// ResolveMany resolves several scopes with a SINGLE override fetch, avoiding an
// N+1 when marking a batch of shops (e.g. the home feed's "Book" buttons). It
// uses the same layering as Resolve, honours and fills the per-scope cache, and
// returns a map keyed by the scope. Scopes already cached cost no DB work.
func (uc *bookingConfigUseCase) ResolveMany(ctx context.Context, scopes []ucinterfaces.ConfigScope) (map[ucinterfaces.ConfigScope]svcbooking.ResolvedConfig, error) {
	out := make(map[ucinterfaces.ConfigScope]svcbooking.ResolvedConfig, len(scopes))

	refsByScope := make(map[ucinterfaces.ConfigScope][]repointerfaces.ConfigOverrideRef)
	refSet := make(map[string]repointerfaces.ConfigOverrideRef)
	now := time.Now()

	for _, scope := range scopes {
		if _, done := out[scope]; done {
			continue // duplicate scope in the input
		}
		uc.mu.RLock()
		cached, ok := uc.cache[scopeKey(scope)]
		uc.mu.RUnlock()
		if ok && now.Before(cached.exp) {
			out[scope] = cached.cfg
			continue
		}
		if _, queued := refsByScope[scope]; queued {
			continue
		}
		refs := configRefs(scope)
		refsByScope[scope] = refs
		for _, r := range refs {
			refSet[string(r.Level)+"|"+r.RefID] = r
		}
	}

	if len(refsByScope) == 0 {
		return out, nil
	}

	allRefs := make([]repointerfaces.ConfigOverrideRef, 0, len(refSet))
	for _, r := range refSet {
		allRefs = append(allRefs, r)
	}
	rows, err := uc.repo.GetOverrides(ctx, allRefs)
	if err != nil {
		return nil, err
	}
	byRef, err := indexOverrideRows(rows)
	if err != nil {
		return nil, err
	}

	uc.mu.Lock()
	for scope, refs := range refsByScope {
		resolved := svcbooking.Resolve(layersFor(refs, byRef))
		out[scope] = resolved
		uc.cache[scopeKey(scope)] = cacheEntry{cfg: resolved, exp: now.Add(configCacheTTL)}
	}
	uc.mu.Unlock()
	return out, nil
}

// configRefs lists the override refs for a scope, most-specific first, ending
// with the platform default.
func configRefs(scope ucinterfaces.ConfigScope) []repointerfaces.ConfigOverrideRef {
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
	return append(refs, repointerfaces.ConfigOverrideRef{Level: domain.ConfigLevelPlatform, RefID: ""})
}

// indexOverrideRows decodes override rows into a (level|refID) → set map.
func indexOverrideRows(rows []domain.BookingConfigOverride) (map[string]svcbooking.OverrideSet, error) {
	byRef := make(map[string]svcbooking.OverrideSet, len(rows))
	for _, row := range rows {
		set := svcbooking.OverrideSet{}
		if len(row.Values) > 0 {
			if err := json.Unmarshal(row.Values, &set); err != nil {
				return nil, fmt.Errorf("decode override %s/%v: %w", row.Level, row.RefID, err)
			}
		}
		byRef[string(row.Level)+"|"+derefStr(row.RefID)] = set
	}
	return byRef, nil
}

// layersFor orders the decoded override sets most-specific-first for a scope.
func layersFor(refs []repointerfaces.ConfigOverrideRef, byRef map[string]svcbooking.OverrideSet) []svcbooking.OverrideSet {
	var layers []svcbooking.OverrideSet
	for _, ref := range refs {
		if set, ok := byRef[string(ref.Level)+"|"+ref.RefID]; ok {
			layers = append(layers, set)
		}
	}
	return layers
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
