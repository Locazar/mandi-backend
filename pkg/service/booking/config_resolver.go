package booking

import (
	"fmt"
	"slices"
)

// OverrideSet is one level's sparse key→value overrides (values as decoded from
// JSON: float64 for numbers, bool, string, []any, map[string]any).
type OverrideSet map[string]any

// ResolvedConfig is the effective config for a scope, with typed accessors.
type ResolvedConfig map[string]any

// Resolve builds the effective config from override layers given
// MOST-SPECIFIC FIRST (e.g. [resource, service, shop, category]). Any key not
// present in a layer falls through to the next; keys absent from every layer
// take the catalog platform default.
//
// Implements: effective(key) = resource ?? service ?? shop ?? category ?? platform default.
func Resolve(layers []OverrideSet) ResolvedConfig {
	out := make(ResolvedConfig, len(catalogList))
	// Start from platform defaults.
	for _, d := range catalogList {
		out[d.Key] = d.Default
	}
	// Apply layers from LEAST specific to MOST specific so the most specific
	// wins. Input is most-specific-first, so iterate in reverse.
	for i := len(layers) - 1; i >= 0; i-- {
		for k, v := range layers[i] {
			if _, known := catalogByKey[k]; !known {
				continue // ignore unknown keys defensively
			}
			out[k] = v
		}
	}
	return out
}

// ResolveKey returns the single effective value for one key given override
// layers most-specific-first, falling back to the catalog default.
func ResolveKey(key string, layers []OverrideSet) (any, bool) {
	def, ok := catalogByKey[key]
	if !ok {
		return nil, false
	}
	for _, layer := range layers {
		if v, present := layer[key]; present {
			return v, true
		}
	}
	return def.Default, true
}

// ── Typed accessors ─────────────────────────────────────────────────────────
// They coerce JSON-decoded values (numbers arrive as float64) and fall back to
// the catalog default if a key is missing or the stored value is the wrong type.

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// Float returns a numeric key as float64.
func (c ResolvedConfig) Float(key string) float64 {
	if v, ok := c[key]; ok {
		if fv, ok := toFloat(v); ok {
			return fv
		}
	}
	if def, ok := catalogByKey[key]; ok {
		if fv, ok := toFloat(def.Default); ok {
			return fv
		}
	}
	return 0
}

// Int returns a numeric key rounded to the nearest int.
func (c ResolvedConfig) Int(key string) int {
	fv := c.Float(key)
	if fv < 0 {
		return int(fv - 0.5)
	}
	return int(fv + 0.5)
}

// Minutes is an alias for Int, for keys measured in minutes (readability).
func (c ResolvedConfig) Minutes(key string) int { return c.Int(key) }

// Bool returns a boolean key.
func (c ResolvedConfig) Bool(key string) bool {
	if v, ok := c[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	if def, ok := catalogByKey[key]; ok {
		if b, ok := def.Default.(bool); ok {
			return b
		}
	}
	return false
}

// String returns a string key ("" if unset/null).
func (c ResolvedConfig) String(key string) string {
	if v, ok := c[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	if def, ok := catalogByKey[key]; ok {
		if s, ok := def.Default.(string); ok {
			return s
		}
	}
	return ""
}

// StringSlice returns a JSON array key as []string.
func (c ResolvedConfig) StringSlice(key string) []string {
	coerce := func(v any) ([]string, bool) {
		arr, ok := v.([]any)
		if !ok {
			return nil, false
		}
		out := make([]string, 0, len(arr))
		for _, e := range arr {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out, true
	}
	if v, ok := c[key]; ok {
		if s, ok := coerce(v); ok {
			return s
		}
	}
	if def, ok := catalogByKey[key]; ok {
		if s, ok := coerce(def.Default); ok {
			return s
		}
	}
	return nil
}

// ── Validation ──────────────────────────────────────────────────────────────

// Validate checks a value against the catalog schema for one key. Returns an
// error describing the first violation, or nil if valid. Used on every override
// write so invalid values are rejected before persistence.
func Validate(key string, value any) error {
	def, ok := catalogByKey[key]
	if !ok {
		return fmt.Errorf("unknown config key %q", key)
	}
	switch def.Type {
	case TypeBool:
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("%s: expected bool", key)
		}
	case TypeString:
		if value == nil {
			return nil // nullable strings (e.g. booking.pausedUntil) are allowed
		}
		if _, ok := value.(string); !ok {
			return fmt.Errorf("%s: expected string", key)
		}
	case TypeEnum:
		s, ok := value.(string)
		if !ok {
			return fmt.Errorf("%s: expected enum string", key)
		}
		if !slices.Contains(def.Enum, s) {
			return fmt.Errorf("%s: %q not in %v", key, s, def.Enum)
		}
	case TypeInt, TypeNumber, TypeDuration:
		fv, ok := toFloat(value)
		if !ok {
			return fmt.Errorf("%s: expected number", key)
		}
		if (def.Type == TypeInt || def.Type == TypeDuration) && fv != float64(int64(fv)) {
			return fmt.Errorf("%s: expected integer, got %v", key, fv)
		}
		if def.Min != nil && fv < *def.Min {
			return fmt.Errorf("%s: %v below min %v", key, fv, *def.Min)
		}
		if def.Max != nil && fv > *def.Max {
			return fmt.Errorf("%s: %v above max %v", key, fv, *def.Max)
		}
	case TypeJSON:
		// Structural types: accept arrays/objects as-is.
		switch value.(type) {
		case []any, map[string]any:
			return nil
		default:
			return fmt.Errorf("%s: expected JSON array/object", key)
		}
	}
	return nil
}

// ValidateLevel checks that a key may be overridden at the given level.
func ValidateLevel(key, level string) error {
	def, ok := catalogByKey[key]
	if !ok {
		return fmt.Errorf("unknown config key %q", key)
	}
	if !slices.Contains(def.LevelsAllowed, level) {
		return fmt.Errorf("%s: not overridable at level %s", key, level)
	}
	return nil
}

// ValidateSet validates a whole override set for a level (value + level checks).
func ValidateSet(level string, set OverrideSet) error {
	for k, v := range set {
		if err := ValidateLevel(k, level); err != nil {
			return err
		}
		if err := Validate(k, v); err != nil {
			return err
		}
	}
	return nil
}
