//go:build integration

package tablebooking

import (
	"context"
	"testing"
)

var allDays = []int{0, 1, 2, 3, 4, 5, 6}

func mealsEnv(t *testing.T) *env {
	e := newEnv(t, 10, "instant")
	e.db.Exec(`DELETE FROM table_slot_inventory WHERE shop_id = ?`, e.shop)
	return e
}

func slotMeals(t *testing.T, e *env) map[string]string {
	sl, err := e.s.SlotsForDay(context.Background(), e.shop, "2026-12-17")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, s := range sl {
		out[s.Time] = s.Meal
	}
	return out
}

func TestMeals_SlotsCarryTheSellersMealWindows(t *testing.T) {
	e := mealsEnv(t)
	ctx := context.Background()
	err := e.s.PutTemplates(ctx, e.shop, []Template{
		{MealPeriod: "lunch", DaysOfWeek: allDays, StartTime: "12:00", EndTime: "14:00", SlotMinutes: 30, CoversPerSlot: 10},
		{MealPeriod: "dinner", DaysOfWeek: allDays, StartTime: "19:00", EndTime: "21:00", SlotMinutes: 30, CoversPerSlot: 10},
	}, "t")
	if err != nil {
		t.Fatal(err)
	}
	m := slotMeals(t, e)
	for tm, want := range map[string]string{"12:00": "lunch", "13:30": "lunch", "19:00": "dinner", "20:30": "dinner"} {
		if m[tm] != want {
			t.Errorf("%s is %q, want %q (%v)", tm, m[tm], want, m)
		}
	}
	// The seller can move dinner earlier: those slots are relabelled lunch-time-free.
	// (Same hours, different meal name: the label follows the window.)
	err = e.s.PutTemplates(ctx, e.shop, []Template{
		{MealPeriod: "lunch", DaysOfWeek: allDays, StartTime: "12:00", EndTime: "14:00", SlotMinutes: 30, CoversPerSlot: 10},
		{MealPeriod: "breakfast", DaysOfWeek: allDays, StartTime: "19:00", EndTime: "21:00", SlotMinutes: 30, CoversPerSlot: 10},
	}, "t")
	if err != nil {
		t.Fatal(err)
	}
	if got := slotMeals(t, e)["19:00"]; got != "breakfast" {
		t.Fatalf("relabel = %q", got)
	}
}

func TestMeals_BlankMealIsInferredAndBadOneRefused(t *testing.T) {
	e := mealsEnv(t)
	ctx := context.Background()
	if err := e.s.PutTemplates(ctx, e.shop, []Template{
		{DaysOfWeek: allDays, StartTime: "12:30", EndTime: "13:30", SlotMinutes: 30, CoversPerSlot: 4},
	}, "t"); err != nil {
		t.Fatal(err)
	}
	if got := slotMeals(t, e)["12:30"]; got != "lunch" {
		t.Fatalf("blank meal at 12:30 = %q", got)
	}
	err := e.s.PutTemplates(ctx, e.shop, []Template{
		{MealPeriod: "brunchish", DaysOfWeek: allDays, StartTime: "12:30", EndTime: "13:30", SlotMinutes: 30, CoversPerSlot: 4},
	}, "t")
	if code(err) != CodeInvalidInput {
		t.Fatalf("bad meal: %v", err)
	}
}

func TestMeals_LegacySlotsWithoutAMealFallBackToTheHour(t *testing.T) {
	e := newEnv(t, 10, "instant") // its slot is inserted without a meal, at 20:00
	sl, _ := e.s.SlotsForDay(context.Background(), e.shop, "2026-12-17")
	if len(sl) != 1 || sl[0].Meal != "dinner" {
		t.Fatalf("legacy slot = %+v", sl)
	}
}

func TestMeals_ChangingHoursKeepsGuestsAndStopsNewOnes(t *testing.T) {
	e := mealsEnv(t)
	ctx := context.Background()
	lunch := Template{MealPeriod: "lunch", DaysOfWeek: allDays, StartTime: "12:00", EndTime: "14:00", SlotMinutes: 30, CoversPerSlot: 10}
	dinner := Template{MealPeriod: "dinner", DaysOfWeek: allDays, StartTime: "19:00", EndTime: "21:00", SlotMinutes: 30, CoversPerSlot: 10}
	if err := e.s.PutTemplates(ctx, e.shop, []Template{lunch, dinner}, "t"); err != nil {
		t.Fatal(err)
	}
	var lunchSlot int64
	e.db.Raw(`SELECT id FROM table_slot_inventory WHERE shop_id = ? AND slot_date = '2026-12-17' AND slot_time = '12:30'`, e.shop).Scan(&lunchSlot)
	b, _, err := e.s.Create(ctx, CreateInput{ShopID: e.shop, CustomerID: "c1", CustomerName: "Asha", CustomerPhone: "+919876543210",
		SlotID: lunchSlot, PartySize: 4, IdempotencyKey: "k-meal-1"})
	if err != nil {
		t.Fatal(err)
	}
	// The restaurant drops lunch entirely.
	if err := e.s.PutTemplates(ctx, e.shop, []Template{dinner}, "t"); err != nil {
		t.Fatal(err)
	}
	m := slotMeals(t, e)
	if _, still := m["12:00"]; still {
		t.Fatalf("an unbooked lunch slot survived: %v", m)
	}
	if _, kept := m["12:30"]; !kept {
		t.Fatalf("the booked lunch slot disappeared: %v", m)
	}
	n, err := e.s.BookingsOutsideWindows(ctx, e.shop)
	if err != nil || n != 1 {
		t.Fatalf("outside windows = %d, %v", n, err)
	}
	// The guest keeps the table, but nobody new can book that slot.
	var st string
	e.db.Raw(`SELECT status FROM table_bookings WHERE id = ?`, b.ID).Scan(&st)
	if st != StatusConfirmed {
		t.Fatalf("guest booking = %s", st)
	}
	av, _ := e.s.Availability(ctx, e.shop, "2026-12-17", 1)
	for _, s := range av {
		if s.ID == lunchSlot {
			t.Fatalf("a slot outside the hours is still offered: %+v", s)
		}
	}
	e.mustReconcile(t)
	// Lunch comes back: the slot opens up again.
	if err := e.s.PutTemplates(ctx, e.shop, []Template{lunch, dinner}, "t"); err != nil {
		t.Fatal(err)
	}
	av, _ = e.s.Availability(ctx, e.shop, "2026-12-17", 1)
	found := false
	for _, s := range av {
		if s.ID == lunchSlot && s.Meal == "lunch" {
			found = true
		}
	}
	if !found {
		t.Fatalf("lunch slot did not reopen: %+v", av)
	}
	if n, _ := e.s.BookingsOutsideWindows(ctx, e.shop); n != 0 {
		t.Fatalf("outside windows after restoring = %d", n)
	}
}

func TestMeals_NearestTimesStayWithinTheSameMeal(t *testing.T) {
	e := mealsEnv(t)
	ctx := context.Background()
	if err := e.s.PutTemplates(ctx, e.shop, []Template{
		{MealPeriod: "lunch", DaysOfWeek: allDays, StartTime: "13:00", EndTime: "15:00", SlotMinutes: 30, CoversPerSlot: 2},
		{MealPeriod: "dinner", DaysOfWeek: allDays, StartTime: "15:30", EndTime: "18:00", SlotMinutes: 30, CoversPerSlot: 8},
	}, "t"); err != nil {
		t.Fatal(err)
	}
	// Fill the 14:00 lunch slot (capacity 2) so a party of 2 is turned away from it.
	var slot int64
	e.db.Raw(`SELECT id FROM table_slot_inventory WHERE shop_id = ? AND slot_date = '2026-12-17' AND slot_time = '14:00'`, e.shop).Scan(&slot)
	if _, _, err := e.s.Create(ctx, CreateInput{ShopID: e.shop, CustomerID: "a", CustomerName: "A", CustomerPhone: "+919876543210", SlotID: slot, PartySize: 2, IdempotencyKey: "k-near-1"}); err != nil {
		t.Fatal(err)
	}
	_, _, err := e.s.Create(ctx, CreateInput{ShopID: e.shop, CustomerID: "b", CustomerName: "B", CustomerPhone: "+919876543211", SlotID: slot, PartySize: 2, IdempotencyKey: "k-near-2"})
	te, ok := err.(*Error)
	if !ok || te.Code != CodeSlotFull {
		t.Fatalf("expected SLOT_FULL: %v", err)
	}
	alts := te.Details.(SlotFullDetails).Alternatives
	if len(alts) == 0 {
		t.Fatal("no alternatives")
	}
	// 14:30 (lunch) is further away than 15:30 (dinner) is not: the nearest time
	// by the clock is 14:30 and 13:30, both lunch. The first alternatives must be lunch.
	if alts[0].Meal != "lunch" {
		t.Fatalf("first alternative is %s %s, want a lunch time: %+v", alts[0].Meal, alts[0].Time, alts)
	}
}

func TestMeals_SnacksIsAMealAndMealOverridesCoverTheWholeMeal(t *testing.T) {
	e := mealsEnv(t)
	ctx := context.Background()
	if err := e.s.PutTemplates(ctx, e.shop, []Template{
		{MealPeriod: "lunch", DaysOfWeek: allDays, StartTime: "12:00", EndTime: "14:00", SlotMinutes: 30, CoversPerSlot: 10},
		{MealPeriod: "snacks", DaysOfWeek: allDays, StartTime: "16:00", EndTime: "17:30", SlotMinutes: 30, CoversPerSlot: 6},
		{MealPeriod: "dinner", DaysOfWeek: allDays, StartTime: "19:00", EndTime: "21:00", SlotMinutes: 30, CoversPerSlot: 10},
	}, "t"); err != nil {
		t.Fatal(err)
	}
	m := slotMeals(t, e)
	if m["16:00"] != "snacks" || m["17:00"] != "snacks" || m["19:00"] != "dinner" {
		t.Fatalf("meals = %v", m)
	}
	// Pause snacks for the day: only snacks close to new guests.
	if err := e.s.ApplyOverride(ctx, e.shop, Override{Type: "pause_meal", Date: "2026-12-17", Meal: "snacks"}, "t"); err != nil {
		t.Fatal(err)
	}
	av, _ := e.s.Availability(ctx, e.shop, "2026-12-17", 1)
	got := map[string]int{}
	for _, s := range av {
		got[s.Meal]++
	}
	if got["snacks"] != 0 || got["lunch"] != 4 || got["dinner"] != 4 {
		t.Fatalf("after pausing snacks: %v", got)
	}
	if err := e.s.ApplyOverride(ctx, e.shop, Override{Type: "resume_meal", Date: "2026-12-17", Meal: "snacks"}, "t"); err != nil {
		t.Fatal(err)
	}
	// Seats for the whole meal; refused below what one of its times already holds.
	var slot int64
	e.db.Raw(`SELECT id FROM table_slot_inventory WHERE shop_id = ? AND slot_date = '2026-12-17' AND slot_time = '19:30'`, e.shop).Scan(&slot)
	if _, _, err := e.s.Create(ctx, CreateInput{ShopID: e.shop, CustomerID: "c", CustomerName: "A", CustomerPhone: "+919876543210", SlotID: slot, PartySize: 7, IdempotencyKey: "k-meal-ov"}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.ApplyOverride(ctx, e.shop, Override{Type: "set_meal_capacity", Date: "2026-12-17", Meal: "dinner", Capacity: 5}, "t"); code(err) != CodeCapacityBelowBooks {
		t.Fatalf("below what is booked: %v", err)
	}
	if err := e.s.ApplyOverride(ctx, e.shop, Override{Type: "set_meal_capacity", Date: "2026-12-17", Meal: "dinner", Capacity: 14}, "t"); err != nil {
		t.Fatal(err)
	}
	for _, s := range mustSlots(t, e) {
		if s.Meal == "dinner" && s.Capacity != 14 {
			t.Fatalf("dinner slot %s capacity %d", s.Time, s.Capacity)
		}
		if s.Meal == "lunch" && s.Capacity != 10 {
			t.Fatalf("lunch slot touched: %+v", s)
		}
	}
	// A meal the day does not have, and bad input.
	if err := e.s.ApplyOverride(ctx, e.shop, Override{Type: "pause_meal", Date: "2026-12-17", Meal: "breakfast"}, "t"); code(err) != CodeNotFound {
		t.Fatalf("no breakfast that day: %v", err)
	}
	if err := e.s.ApplyOverride(ctx, e.shop, Override{Type: "pause_meal", Date: "2026-12-17", Meal: "brunch"}, "t"); code(err) != CodeInvalidInput {
		t.Fatalf("bad meal: %v", err)
	}
	e.mustReconcile(t)
}

func mustSlots(t *testing.T, e *env) []Slot {
	sl, err := e.s.SlotsForDay(context.Background(), e.shop, "2026-12-17")
	if err != nil {
		t.Fatal(err)
	}
	return sl
}
