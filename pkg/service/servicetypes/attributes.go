package servicetypes

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// The attribute definitions are the ones products already use
// (sub_type_attributes and sub_type_attribute_options), read per sub-category.
// A service stores the values a seller entered on its booking_services row.

// Field types an attribute can have. Anything else in the table is shown as one
// of these, so a service form never meets a type it cannot draw.
const (
	TypeDropdown = "dropdown"
	TypeNumber   = "number"
	TypeText     = "text"
)

// MaxTextLen caps a free-text attribute value.
const MaxTextLen = 200

// Attribute is one question asked when a service is added.
type Attribute struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Options  []string `json:"options"`
}

// Value is one answer. Services keep an ordered list of these, in the order of
// the definitions, so every client shows them the same way.
type Value struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
}

// BadAttributeError is a value the seller entered that cannot be accepted. Its
// text is written for the seller.
type BadAttributeError struct{ Msg string }

func (e *BadAttributeError) Error() string { return e.Msg }

type attrRow struct {
	ID            string
	SubCategoryID string
	FieldName     string
	FieldType     string
	IsRequired    bool
}

type optRow struct {
	SubTypeAttributeID string
	OptionValue        string
}

func normalizeType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case TypeNumber:
		return TypeNumber
	case TypeDropdown, "select":
		return TypeDropdown
	case "boolean":
		return TypeDropdown // shown as Yes / No
	default:
		return TypeText
	}
}

// attributesFor reads the definitions for the given sub-categories, in the
// order the admin set, with each dropdown's options.
func (s *Store) attributesFor(ctx context.Context, subIDs []string) (map[string][]Attribute, error) {
	out := map[string][]Attribute{}
	if len(subIDs) == 0 {
		return out, nil
	}
	var attrs []attrRow
	if err := s.db.WithContext(ctx).Raw(`
		SELECT id, sub_category_id, field_name, field_type, is_required
		FROM sub_type_attributes
		WHERE sub_category_id IN ?
		ORDER BY sub_category_id, sort_order, field_name`, subIDs).Scan(&attrs).Error; err != nil {
		return nil, err
	}
	if len(attrs) == 0 {
		return out, nil
	}
	var opts []optRow
	if err := s.db.WithContext(ctx).Raw(`
		SELECT o.sub_type_attribute_id, o.option_value
		FROM sub_type_attribute_options o
		JOIN sub_type_attributes a ON a.id = o.sub_type_attribute_id
		WHERE a.sub_category_id IN ?
		ORDER BY o.sub_type_attribute_id, o.sort_order, o.option_value`, subIDs).Scan(&opts).Error; err != nil {
		return nil, err
	}
	byAttr := map[string][]string{}
	for _, o := range opts {
		byAttr[o.SubTypeAttributeID] = append(byAttr[o.SubTypeAttributeID], o.OptionValue)
	}
	for _, a := range attrs {
		at := Attribute{ID: a.ID, Name: a.FieldName, Type: normalizeType(a.FieldType), Required: a.IsRequired, Options: []string{}}
		if strings.EqualFold(a.FieldType, "boolean") {
			at.Options = []string{"Yes", "No"}
		}
		if at.Type == TypeDropdown && len(byAttr[a.ID]) > 0 {
			at.Options = byAttr[a.ID]
		}
		out[a.SubCategoryID] = append(out[a.SubCategoryID], at)
	}
	return out, nil
}

// BuildValues checks what the seller entered against the definitions and
// returns the answers in definition order. An empty answer is skipped unless
// the attribute is required. Names that are not defined are ignored, so a
// client can never store a field the admin did not ask for.
func BuildValues(defs []Attribute, in map[string]any) ([]Value, error) {
	out := []Value{}
	for _, d := range defs {
		raw, present := in[d.Name]
		if s, ok := raw.(string); ok {
			raw = strings.TrimSpace(s)
		}
		if !present || raw == nil || raw == "" {
			if d.Required {
				return nil, &BadAttributeError{Msg: d.Name + " is required"}
			}
			continue
		}
		switch d.Type {
		case TypeNumber:
			var n float64
			switch v := raw.(type) {
			case float64:
				n = v
			case int:
				n = float64(v)
			case string:
				f, err := strconv.ParseFloat(v, 64)
				if err != nil {
					return nil, &BadAttributeError{Msg: d.Name + " must be a number"}
				}
				n = f
			default:
				return nil, &BadAttributeError{Msg: d.Name + " must be a number"}
			}
			if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 1e9 {
				return nil, &BadAttributeError{Msg: d.Name + " must be a number from 0 to 1,000,000,000"}
			}
			out = append(out, Value{Name: d.Name, Value: n})
		case TypeDropdown:
			v, ok := raw.(string)
			if !ok {
				return nil, &BadAttributeError{Msg: d.Name + ": choose one of the listed options"}
			}
			found := false
			for _, o := range d.Options {
				if o == v {
					found = true
					break
				}
			}
			if !found {
				return nil, &BadAttributeError{Msg: d.Name + ": choose one of the listed options"}
			}
			out = append(out, Value{Name: d.Name, Value: v})
		default:
			v, ok := raw.(string)
			if !ok {
				return nil, &BadAttributeError{Msg: d.Name + " must be text"}
			}
			if utf8.RuneCountInString(v) > MaxTextLen {
				return nil, &BadAttributeError{Msg: fmt.Sprintf("%s is too long (at most %d characters)", d.Name, MaxTextLen)}
			}
			out = append(out, Value{Name: d.Name, Value: v})
		}
	}
	return out, nil
}

// SaveValues stores the answers on the shop's service for this type. It is
// only called once the service exists.
func (s *Store) SaveValues(ctx context.Context, shopID, subCategoryID string, vals []Value) error {
	b, err := json.Marshal(vals)
	if err != nil {
		return err
	}
	res := s.db.WithContext(ctx).Exec(`
		UPDATE booking_services SET attributes = ?::jsonb, updated_at = NOW()
		WHERE shop_id = ? AND sub_category_id = ?`, string(b), shopID, subCategoryID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ServiceValues returns the saved answers for the given services, keyed by
// service id. Services with none are left out.
func (s *Store) ServiceValues(ctx context.Context, serviceIDs []string) (map[string][]Value, error) {
	out := map[string][]Value{}
	if len(serviceIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ID         string
		Attributes string
	}
	if err := s.db.WithContext(ctx).Raw(`
		SELECT id, attributes::text AS attributes FROM booking_services
		WHERE id IN ? AND attributes <> '[]'::jsonb`, serviceIDs).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		var vals []Value
		if json.Unmarshal([]byte(r.Attributes), &vals) == nil && len(vals) > 0 {
			out[r.ID] = vals
		}
	}
	return out, nil
}

var defaultStore atomic.Pointer[Store]

// SetDefault installs the store the public booking handler reads service
// answers from, the same way the feature switches are installed.
func SetDefault(s *Store) { defaultStore.Store(s) }

// Default returns the installed store, or nil.
func Default() *Store { return defaultStore.Load() }

// ShopType is one service type as the seller's Services tab needs it: the
// questions, and what this shop has answered if it has the service.
type ShopType struct {
	SubCategoryID string      `json:"sub_category_id"`
	Name          string      `json:"name"`
	ServiceID     string      `json:"service_id"`
	Attributes    []Attribute `json:"attributes"`
	Values        []Value     `json:"values"`
}

// ShopView returns the questions for every service type, with the shop's saved
// answers where the shop already has that service. Types with no questions are
// left out, so the app only hears about what it can ask.
func (s *Store) ShopView(ctx context.Context, shopID string) ([]ShopType, error) {
	types, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID            string
		SubCategoryID string
		Attributes    string
	}
	if err := s.db.WithContext(ctx).Raw(`
		SELECT id, sub_category_id, attributes::text AS attributes
		FROM booking_services WHERE shop_id = ?`, shopID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	type own struct {
		id     string
		values []Value
	}
	mine := map[string]own{}
	for _, r := range rows {
		o := own{id: r.ID, values: []Value{}}
		var vals []Value
		if json.Unmarshal([]byte(r.Attributes), &vals) == nil && vals != nil {
			o.values = vals
		}
		mine[r.SubCategoryID] = o
	}
	out := make([]ShopType, 0, len(types))
	for _, t := range types {
		if len(t.Attributes) == 0 {
			continue
		}
		o := mine[t.ID]
		vals := o.values
		if vals == nil {
			vals = []Value{}
		}
		out = append(out, ShopType{SubCategoryID: t.ID, Name: t.Name, ServiceID: o.id, Attributes: t.Attributes, Values: vals})
	}
	return out, nil
}
