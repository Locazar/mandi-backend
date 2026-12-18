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

// mealSQL is a slot's meal in SQL: its stored label, or the one its hour
// implies for rows that predate meals (matches mealByHour).
const mealSQL = `(CASE WHEN meal_period IN ('breakfast','lunch','snacks','dinner') THEN meal_period
	WHEN EXTRACT(HOUR FROM slot_time) < 11 THEN 'breakfast'
	WHEN EXTRACT(HOUR FROM slot_time) < 16 THEN 'lunch' ELSE 'dinner' END)`

// Meals a restaurant can run windows for.
var validMeals = map[string]bool{"breakfast": true, "lunch": true, "snacks": true, "dinner": true}

// mealByHour is the meal a time of day belongs to when nothing says otherwise.
func mealByHour(hhmm string) string {
	h := 12
	if len(hhmm) >= 2 {
		fmt.Sscanf(hhmm[:2], "%d", &h)
	}
	switch {
	case h < 11:
		return "breakfast"
	case h < 16:
		return "lunch"
	default:
		return "dinner"
	}
}

// mealOrByTime returns the stored meal, or the one the hour implies for rows
// that predate meals.
func mealOrByTime(meal, hhmm string) string {
	if validMeals[meal] {
		return meal
	}
	return mealByHour(hhmm)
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
		tpls[i].MealPeriod = strings.ToLower(strings.TrimSpace(tpls[i].MealPeriod))
		if tpls[i].MealPeriod == "" {
			tpls[i].MealPeriod = mealByHour(tpls[i].StartTime)
		}
		if !validMeals[tpls[i].MealPeriod] {
			return newErr(CodeInvalidInput, "Choose breakfast, lunch, snacks or dinner for each time window")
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
	if _, err = s.GenerateInventory(ctx, shopID, InventoryDays); err != nil {
		return err
	}
	return s.applyWindows(ctx, shopID, tpls)
}

// windowAt reports which template (if any) puts a slot at minute-of-day m on
// weekday dow.
func windowAt(tpls []Template, dow, m int) (Template, bool) {
	var hit Template
	found := false
	for _, t := range tpls {
		on := false
		for _, x := range t.DaysOfWeek {
			if x == dow {
				on = true
			}
		}
		if !on {
			continue
		}
		st, _ := parseHM(t.StartTime)
		en, _ := parseHM(t.EndTime)
		step := t.SlotMinutes + t.BufferMinutes
		if step > 0 && m >= st && m < en && (m-st)%step == 0 {
			hit, found = t, true // the later window wins, as in generation
		}
	}
	return hit, found
}

// applyWindows brings future slots that already hold bookings in line with the
// new windows: their meal label follows the window, a slot that no window
// covers any more stops taking new guests (the guests already booked keep
// their table), and a slot a window covers again gets its seats back.
func (s *Service) applyWindows(ctx context.Context, shopID string, tpls []Template) error {
	type row struct {
		ID       int64
		Date     string
		Time     string
		Capacity int
		Booked   int
		Held     int
		Meal     string
	}
	var rows []row
	if err := s.db.WithContext(ctx).Raw(`
		SELECT id, slot_date::text AS date, to_char(slot_time,'HH24:MI') AS time, capacity, booked, held,
		       meal_period AS meal
		FROM table_slot_inventory WHERE shop_id = ? AND slot_date >= ?::date`,
		shopID, s.localToday(ctx, shopID)).Scan(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		day, err := time.Parse("2006-01-02", r.Date)
		if err != nil {
			continue
		}
		m, _ := parseHM(r.Time)
		t, covered := windowAt(tpls, int(day.Weekday()), m)
		used := r.Booked + r.Held
		switch {
		case covered:
			capacity := r.Capacity
			// A slot that was shrunk to its bookings when its window was removed
			// is opened up again with the window.
			if used > 0 && r.Capacity == used && t.CoversPerSlot > r.Capacity {
				capacity = t.CoversPerSlot
			}
			if t.MealPeriod != r.Meal || capacity != r.Capacity {
				if err := s.db.WithContext(ctx).Exec(
					`UPDATE table_slot_inventory SET meal_period = ?, capacity = ? WHERE id = ?`,
					t.MealPeriod, capacity, r.ID).Error; err != nil {
					return err
				}
			}
		case used > 0 && r.Capacity > used:
			if err := s.db.WithContext(ctx).Exec(
				`UPDATE table_slot_inventory SET capacity = ? WHERE id = ?`, used, r.ID).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// BookingsOutsideWindows counts live bookings on future slots that no window
// covers (they keep their table; the restaurant should know).
func (s *Service) BookingsOutsideWindows(ctx context.Context, shopID string) (int, error) {
	tpls, err := s.ListTemplates(ctx, shopID)
	if err != nil {
		return 0, err
	}
	var rows []struct {
		Date string
		Time string
		N    int
	}
	if err := s.db.WithContext(ctx).Raw(`
		SELECT i.slot_date::text AS date, to_char(i.slot_time,'HH24:MI') AS time, COUNT(b.id) AS n
		FROM table_slot_inventory i JOIN table_bookings b ON b.slot_id = i.id
		WHERE i.shop_id = ? AND i.slot_date >= ?::date
		  AND b.status IN ('PENDING_SELLER','CONFIRMED','ARRIVED','SEATED')
		GROUP BY 1, 2`, shopID, s.localToday(ctx, shopID)).Scan(&rows).Error; err != nil {
		return 0, err
	}
	total := 0
	for _, r := range rows {
		day, err := time.Parse("2006-01-02", r.Date)
		if err != nil {
			continue
		}
		m, _ := parseHM(r.Time)
		if _, ok := windowAt(tpls, int(day.Weekday()), m); !ok {
			total += r.N
		}
	}
	return total, nil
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
			meals := map[int]string{}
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
					meals[m] = t.MealPeriod
				}
			}
			sort.Ints(times)
			for _, m := range times {
				res := s.db.WithContext(ctx).Exec(`
					INSERT INTO table_slot_inventory (shop_id, slot_date, slot_time, capacity, meal_period)
					VALUES (?, ?::date, ?::time, ?, ?)
					ON CONFLICT (shop_id, slot_date, slot_time) DO NOTHING`,
					shop, dateStr, fmtHM(m), caps[m], mealOrByTime(meals[m], fmtHM(m)))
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
	Type     string `json:"type"` // pause_slot | resume_slot | block_date | unblock_date | set_capacity | pause_meal | resume_meal | set_meal_capacity
	SlotID   int64  `json:"slot_id,omitempty"`
	Date     string `json:"date,omitempty"`
	Capacity int    `json:"capacity,omitempty"`
	// Meal (with Date) addresses every slot of one meal on that day.
	Meal string `json:"meal,omitempty"`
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
	case "pause_meal", "resume_meal":
		if _, err := time.Parse("2006-01-02", o.Date); err != nil {
			return newErr(CodeInvalidInput, "Date must look like 2026-12-31")
		}
		if !validMeals[o.Meal] {
			return newErr(CodeInvalidInput, "Choose breakfast, lunch, snacks or dinner")
		}
		status := "paused"
		if o.Type == "resume_meal" {
			status = "open"
		}
		// Slots the guest-facing label puts in this meal, including older rows
		// that have no label and follow the hour.
		res := s.db.WithContext(ctx).Exec(`
			UPDATE table_slot_inventory SET status = ?, version = version + 1
			WHERE shop_id = ? AND slot_date = ?::date AND status IN ('open','paused')
			  AND `+mealSQL+` = ?`, status, shopID, o.Date, o.Meal)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return newErr(CodeNotFound, "There are no times for that meal on this day")
		}
		s.audit(ctx, actor, "override."+o.Type, "meal", o.Date+"/"+o.Meal, nil, o)
	case "set_meal_capacity":
		if _, err := time.Parse("2006-01-02", o.Date); err != nil {
			return newErr(CodeInvalidInput, "Date must look like 2026-12-31")
		}
		if !validMeals[o.Meal] {
			return newErr(CodeInvalidInput, "Choose breakfast, lunch, snacks or dinner")
		}
		if o.Capacity < 0 || o.Capacity > 500 {
			return newErr(CodeInvalidInput, "Seats must be between 0 and 500")
		}
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var most, n int
			if err := tx.Raw(`
				SELECT COALESCE(MAX(booked + held), 0), COUNT(*) FROM table_slot_inventory
				WHERE shop_id = ? AND slot_date = ?::date AND `+mealSQL+` = ?`,
				shopID, o.Date, o.Meal).Row().Scan(&most, &n); err != nil {
				return err
			}
			if n == 0 {
				return newErr(CodeNotFound, "There are no times for that meal on this day")
			}
			if o.Capacity < most {
				e := errf(CodeCapacityBelowBooks, "%d seats are already booked at one of these times, so it cannot go below that", most)
				e.Details = map[string]int{"booked": most}
				return e
			}
			if err := tx.Exec(`
				UPDATE table_slot_inventory SET capacity = ?, version = version + 1
				WHERE shop_id = ? AND slot_date = ?::date AND `+mealSQL+` = ?`,
				o.Capacity, shopID, o.Date, o.Meal).Error; err != nil {
				return err
			}
			s.audit(ctx, actor, "override.set_meal_capacity", "meal", o.Date+"/"+o.Meal, nil, o)
			return nil
		})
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

// WalkInSlot picks the table slot a guest who is here now is seated in: the
// latest open slot that has started (within the last 3 hours) and still has
// room for the party, else the next open slot within the hour. Staff without
// the seller app cannot choose a slot, so this does it for them.
func (s *Service) WalkInSlot(ctx context.Context, shopID string, party int) (int64, error) {
	now := s.now().In(s.loc(ctx, shopID))
	slots, err := s.SlotsForDay(ctx, shopID, now.Format("2006-01-02"))
	if err != nil {
		return 0, err
	}
	at := func(hhmm string) (time.Time, bool) {
		t, err := time.ParseInLocation("15:04", hhmm, now.Location())
		if err != nil {
			return time.Time{}, false
		}
		return time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location()), true
	}
	var best, later int64
	var bestT, laterT time.Time
	for _, sl := range slots {
		if sl.Status != "open" || sl.Available < party {
			continue
		}
		t, ok := at(sl.Time)
		if !ok {
			continue
		}
		switch {
		case !t.After(now) && now.Sub(t) <= 3*time.Hour:
			if best == 0 || t.After(bestT) {
				best, bestT = sl.ID, t
			}
		case t.After(now) && t.Sub(now) <= time.Hour:
			if later == 0 || t.Before(laterT) {
				later, laterT = sl.ID, t
			}
		}
	}
	switch {
	case best != 0:
		return best, nil
	case later != 0:
		return later, nil
	}
	return 0, newErr(CodeSlotFull, "There is no free table for that many guests right now. Ask the manager.")
}

// LocalDate is today's date (YYYY-MM-DD) where the restaurant is.
func (s *Service) LocalDate(ctx context.Context, shopID string) string {
	return s.now().In(s.loc(ctx, shopID)).Format("2006-01-02")
}
