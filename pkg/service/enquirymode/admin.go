package enquirymode

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

// Taxonomy levels an enquiry mode can be set on.
const (
	LevelDepartment  = "department"
	LevelCategory    = "category"
	LevelSubCategory = "sub_category"
)

// ErrInvalid is returned for an unknown level or mode.
var ErrInvalid = errors.New("invalid enquiry mode request")

// ErrNotFound is returned when the taxonomy row does not exist.
var ErrNotFound = errors.New("taxonomy row not found")

var levelTable = map[string]string{
	LevelDepartment:  "departments",
	LevelCategory:    "categories",
	LevelSubCategory: "sub_categories",
}

// Setting is one flagged taxonomy row.
type Setting struct {
	Level string `json:"level"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Mode  string `json:"mode"` // AVAILABILITY_ONLY or NEGOTIATION
}

// Set flags a taxonomy row. mode is AVAILABILITY_ONLY, NEGOTIATION, or empty
// (or "INHERIT") to clear it back to inheriting from the level above.
func Set(ctx context.Context, db *gorm.DB, level, id, mode string) error {
	table, ok := levelTable[level]
	if !ok || id == "" {
		return fmt.Errorf("%w: unknown level or missing id", ErrInvalid)
	}
	var value any
	switch mode {
	case StoredAvailabilityOnly, StoredNegotiation:
		value = mode
	case "", "INHERIT":
		value = nil
	default:
		return fmt.Errorf("%w: mode must be AVAILABILITY_ONLY, NEGOTIATION or INHERIT", ErrInvalid)
	}
	res := db.WithContext(ctx).Table(table).Where("id = ?", id).Update("enquiry_mode", value)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// List returns every flagged row, with names, for the admin screen.
func List(ctx context.Context, db *gorm.DB) ([]Setting, error) {
	out := []Setting{}
	for _, level := range []string{LevelDepartment, LevelCategory, LevelSubCategory} {
		var rows []struct {
			ID          string
			Name        string
			EnquiryMode string
		}
		if err := db.WithContext(ctx).Table(levelTable[level]).Select("id, name, enquiry_mode").
			Where("enquiry_mode IS NOT NULL").Order("name").Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			out = append(out, Setting{Level: level, ID: r.ID, Name: r.Name, Mode: r.EnquiryMode})
		}
	}
	return out, nil
}
