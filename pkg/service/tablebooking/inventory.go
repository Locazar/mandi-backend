package tablebooking

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"
	"gorm.io/gorm"
)

func parseHM(s string) (int, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("time %q must look like 19:30", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

func fmtHM(min int) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }

// ListTemplates returns the restaurant's slot templates.
func (s *Service) ListTemplates(ctx context.Context, shopID string) ([]Template, error) {
	type row struct {
		ID            int64
		MealPeriod    string
		DaysOfWeek    pq.Int64Array `gorm:"type:int[]"`
		StartTime     string
		EndTime       string
		SlotMinutes   int
		CoversPerSlot int
		BufferMinutes int
	}
	var rows []row
	err := s.db.WithContext(ctx).Raw(`
		SELECT id, meal_period, days_of_week, to_char(start_time,'HH24:MI') AS start_time,
		       to_char(end_time,'HH24:MI') AS end_time, slot_minutes, covers_per_slot, buffer_minutes
		FROM table_slot_templates WHERE shop_id = ? ORDER BY start_time, id`, shopID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Template, 0, len(rows))
	for _, r := range rows {
		days := make([]int, 0, len(r.DaysOfWeek))
		for _, d := range r.DaysOfWeek {
			days = append(days, int(d))
		}
		out = append(out, Template{ID: r.ID, MealPeriod: r.MealPeriod, DaysOfWeek: days,
			StartTime: r.StartTime, EndTime: r.EndTime, SlotMinutes: r.SlotMinutes,
			CoversPerSlot: r.CoversPerSlot, BufferMinutes: r.BufferMinutes})
	}
	return out, nil
}

func validateTemplate(t Template) (int, int, error) {
	if t.SlotMinutes != 15 && t.SlotMinutes != 30 {
		return 0, 0, newErr(CodeInvalidInput, "Slot length must be 15 or 30 minutes")
	}
	if t.CoversPerSlot < 1 || t.CoversPerSlot > 500 {
		return 0, 0, newErr(CodeInvalidInput, "Seats per slot must be between 1 and 500")
	}
	if t.BufferMinutes < 0 || t.BufferMinutes > 240 {
		return 0, 0, newErr(CodeInvalidInput, "Buffer must be between 0 and 240 minutes")
	}
	if len(t.DaysOfWeek) == 0 {
		return 0, 0, newErr(CodeInvalidInput, "Pick at least one day")
	}
	for _, d := range t.DaysOfWeek {
		if d < 0 || d > 6 {
			return 0, 0, newErr(CodeInvalidInput, "Days must be 0 (Sunday) to 6 (Saturday)")
		}
	}
	st, err := parseHM(t.StartTime)
	if err != nil {
		return 0, 0, newErr(CodeInvalidInput, err.Error())
	}
	en, err := parseHM(t.EndTime)
	if err != nil {
		return 0, 0, newErr(CodeInvalidInput, err.Error())
	}
	if en <= st {
		return 0, 0, newErr(CodeInvalidInput, "Closing time must be after the opening time")
	}
	return st, en, nil
}

// PutTemplates replaces the restaurant's slot templates and rebuilds future
// inventory. Future slots nobody has booked are rebuilt from the new
// templates; slots that already hold bookings are left alone, so a template
// edit can never strand a guest.
func (s *Service) PutTemplates(ctx context.Context, shopID string, tpls []Template, actor string) error {
	if len(tpls) > 12 {
		return newErr(CodeInvalidInput, "At most 12 slot templates")
	}
	for i := range tpls {
		if _, _, err := validateTemplate(tpls[i]); err != nil {
			return err
		}
		if tpls[i].MealPeriod == "" {
			tpls[i].MealPeriod = "dinner"
		}
	}
	before, _ := s.ListTemplates(ctx, shopID)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`DELETE FROM table_slot_templates WHERE shop_id = ?`, shopID).Error; err != nil {
			return err
		}
		for _, t := range tpls {
			days := make(pq.Int64Array, 0, len(t.DaysOfWeek))
			for _, d := range t.DaysOfWeek {
				days = append(days, int64(d))
			}
			if err := tx.Exec(`
				INSERT INTO table_slot_templates (shop_id, meal_period, days_of_week, start_time, end_time,
				  slot_minutes, covers_per_slot, buffer_minutes)
				VALUES (?,?,?,?,?,?,?,?)`, shopID, t.MealPeriod, days, t.StartTime, t.EndTime,
				t.SlotMinutes, t.CoversPerSlot, t.BufferMinutes).Error; err != nil {
				return err
			}
		}
		// Unbooked future slots are rebuilt below from the new templates.
		return tx.Exec(`
			DELETE FROM table_slot_inventory i
			WHERE i.shop_id = ? AND i.slot_date >= ?::date AND i.booked = 0 AND i.held = 0
			  AND NOT EXISTS (SELECT 1 FROM table_bookings b WHERE b.slot_id = i.id)`,
			shopID, s.localToday(ctx, shopID)).Error
	})
	if err != nil {
		return err
	}
	s.audit(ctx, actor, "templates.replace", "shop", shopID, before, tpls)
	_, err = s.GenerateInventory(ctx, shopID, InventoryDays)
	return err
}

func (s *Service) loc(ctx context.Context, shopID string) *time.Location {
	st, _ := s.GetSettings(ctx, shopID)
	l, err := time.LoadLocation(st.Timezone)
	if err != nil {
		l, _ = time.LoadLocation(defaultTZ)
	}
	if l == nil {
		l = time.UTC
	}
	return l
}

func (s *Service) localToday(ctx context.Context, shopID string) string {
	return s.now().In(s.loc(ctx, shopID)).Format("2006-01-02")
}

// GenerateInventory creates slot rows for the next [days] days from the
// restaurant's templates. Safe to run repeatedly: existing rows are never
// touched, so it creates no duplicates and never reduces `booked`. When
// shopID is empty it covers every restaurant that has templates.
func (s *Service) GenerateInventory(ctx context.Context, shopID string, days int) (int, error) {
	var shops []string
	if shopID != "" {
		shops = []string{shopID}
	} else if err := s.db.WithContext(ctx).Raw(`SELECT DISTINCT shop_id FROM table_slot_templates`).Scan(&shops).Error; err != nil {
		return 0, err
	}
	created := 0
	for _, shop := range shops {
		tpls, err := s.ListTemplates(ctx, shop)
		if err != nil {
			return created, err
		}
		if len(tpls) == 0 {
			continue
		}
		loc := s.loc(ctx, shop)
		today := s.now().In(loc)
		for d := 0; d <= days; d++ {
			day := today.AddDate(0, 0, d)
			dow := int(day.Weekday())
			dateStr := day.Format("2006-01-02")
			var times []int
			caps := map[int]int{}
			for _, t := range tpls {
				onDay := false
				for _, x := range t.DaysOfWeek {
					if x == dow {
						onDay = true
					}
				}
				if !onDay {
					continue
				}
				st, _ := parseHM(t.StartTime)
				en, _ := parseHM(t.EndTime)
				// Slots are spaced by slot length plus the turnover buffer.
				step := t.SlotMinutes + t.BufferMinutes
				for m := st; m < en; m += step {
					if _, seen := caps[m]; !seen {
						times = append(times, m)
					}
					caps[m] = t.CoversPerSlot
				}
			}
			sort.Ints(times)
			for _, m := range times {
				res := s.db.WithContext(ctx).Exec(`
					INSERT INTO table_slot_inventory (shop_id, slot_date, slot_time, capacity)
					VALUES (?, ?::date, ?::time, ?)
					ON CONFLICT (shop_id, slot_date, slot_time) DO NOTHING`,
					shop, dateStr, fmtHM(m), caps[m])
				if res.Error != nil {
					return created, res.Error
				}
				created += int(res.RowsAffected)
			}
		}
	}
	return created, nil
}

// ── Overrides ───────────────────────────────────────────────────────────────

// Override is one availability change.
type Override struct {
	Type     string `json:"type"` // pause_slot | resume_slot | block_date | unblock_date | set_capacity
	SlotID   int64  `json:"slot_id,omitempty"`
	Date     string `json:"date,omitempty"`
	Capacity int    `json:"capacity,omitempty"`
}

// ApplyOverride updates inventory rows directly and records it in the audit
// log. Reducing capacity below what is already booked is refused.
func (s *Service) ApplyOverride(ctx context.Context, shopID string, o Override, actor string) error {
	switch o.Type {
	case "pause_slot", "resume_slot":
		status := "paused"
		if o.Type == "resume_slot" {
			status = "open"
		}
		// A day that was blocked stays blocked: only paused ↔ open flips here.
		res := s.db.WithContext(ctx).Exec(`
			UPDATE table_slot_inventory SET status = ?, version = version + 1
			WHERE id = ? AND shop_id = ? AND status IN ('open','paused')`, status, o.SlotID, shopID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return newErr(CodeNotFound, "That time slot was not found")
		}
		s.audit(ctx, actor, "override."+o.Type, "slot", fmt.Sprint(o.SlotID), nil, o)
	case "block_date", "unblock_date":
		if _, err := time.Parse("2006-01-02", o.Date); err != nil {
			return newErr(CodeInvalidInput, "Date must look like 2026-12-31")
		}
		from, to := "open", "closed"
		if o.Type == "unblock_date" {
			from, to = "closed", "open"
		}
		res := s.db.WithContext(ctx).Exec(`
			UPDATE table_slot_inventory SET status = ?, version = version + 1
			WHERE shop_id = ? AND slot_date = ?::date AND status = ?`, to, shopID, o.Date, from)
		if res.Error != nil {
			return res.Error
		}
		s.audit(ctx, actor, "override."+o.Type, "date", o.Date, nil, o)
	case "set_capacity":
		if o.Capacity < 0 || o.Capacity > 500 {
			return newErr(CodeInvalidInput, "Seats must be between 0 and 500")
		}
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var booked, held, capacity int
			if err := tx.Raw(`SELECT booked, held, capacity FROM table_slot_inventory WHERE id = ? AND shop_id = ? FOR UPDATE`,
				o.SlotID, shopID).Row().Scan(&booked, &held, &capacity); err != nil {
				return newErr(CodeNotFound, "That time slot was not found")
			}
			if o.Capacity < booked+held {
				e := errf(CodeCapacityBelowBooks, "%d seats are already booked at this time, so it cannot go below that", booked+held)
				e.Details = map[string]int{"booked": booked, "held": held}
				return e
			}
			if err := tx.Exec(`UPDATE table_slot_inventory SET capacity = ?, version = version + 1 WHERE id = ?`, o.Capacity, o.SlotID).Error; err != nil {
				return err
			}
			s.audit(ctx, actor, "override.set_capacity", "slot", fmt.Sprint(o.SlotID),
				map[string]int{"capacity": capacity}, map[string]int{"capacity": o.Capacity})
			return nil
		})
	default:
		return newErr(CodeInvalidInput, "Unknown override type")
	}
	return nil
}

// SlotsForDay lists every slot on a date (all statuses) for the seller.
func (s *Service) SlotsForDay(ctx context.Context, shopID, date string) ([]Slot, error) {
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return nil, newErr(CodeInvalidInput, "Date must look like 2026-12-31")
	}
	var rows []slotRow
	if err := s.db.WithContext(ctx).Raw(slotSelect+` WHERE i.shop_id = ? AND i.slot_date = ?::date ORDER BY i.slot_time`,
		shopID, date).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Slot, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.slot())
	}
	return out, nil
}
