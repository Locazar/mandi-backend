//go:build integration

package tablebooking

import (
	"context"
	"testing"
	"time"
)

// While a restaurant is open, today's remaining times must reach the customer:
// from 30 minutes ahead until the last slot of the day.
func TestToday_TimesShowWhileOpen(t *testing.T) {
	e := mealsEnv(t)
	ctx := context.Background()
	ist := time.FixedZone("IST", 5*3600+1800)
	day := time.Date(2026, 12, 17, 0, 0, 0, 0, ist)
	at := func(h, m int) {
		e.s.SetClock(func() time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) })
	}

	at(9, 0)
	if err := e.s.PutTemplates(ctx, e.shop, []Template{
		{MealPeriod: "lunch", DaysOfWeek: allDays, StartTime: "12:00", EndTime: "15:00", SlotMinutes: 30, CoversPerSlot: 10},
		{MealPeriod: "dinner", DaysOfWeek: allDays, StartTime: "19:00", EndTime: "22:00", SlotMinutes: 30, CoversPerSlot: 10},
	}, "t"); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		h, m  int
		first string // first bookable time today ("" = none)
	}{
		{9, 0, "12:00"},
		{11, 30, "12:00"},
		{11, 45, "12:30"},
		{13, 10, "14:00"}, // 13:30 is under 30 min away
		{14, 0, "14:30"},
		{14, 31, "19:00"}, // lunch over, dinner next
		{19, 0, "19:30"},
		{21, 0, "21:30"},
		{21, 31, ""}, // nothing left today
	}
	for _, c := range cases {
		at(c.h, c.m)
		sl, err := e.s.Availability(ctx, e.shop, "2026-12-17", 2)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if len(sl) > 0 {
			got = sl[0].Time
		}
		if got != c.first {
			t.Errorf("at %02d:%02d first time today = %q, want %q", c.h, c.m, got, c.first)
		}
		dates, _ := e.s.OpenDates(ctx, e.shop, 2)
		has := len(dates) > 0 && dates[0] == "2026-12-17"
		if has != (c.first != "") {
			t.Errorf("at %02d:%02d today in open dates = %v, want %v (%v)", c.h, c.m, has, c.first != "", dates)
		}
	}
}

// The guest's full day view lists every time of every meal (lunch and dinner
// alike) and says which ones cannot be booked, instead of hiding them.
func TestToday_FullDayListsEveryMeal(t *testing.T) {
	e := mealsEnv(t)
	ctx := context.Background()
	ist := time.FixedZone("IST", 5*3600+1800)
	e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 13, 10, 0, 0, ist) })
	if err := e.s.PutTemplates(ctx, e.shop, []Template{
		{MealPeriod: "lunch", DaysOfWeek: allDays, StartTime: "12:00", EndTime: "15:00", SlotMinutes: 30, CoversPerSlot: 10},
		{MealPeriod: "dinner", DaysOfWeek: allDays, StartTime: "19:00", EndTime: "22:00", SlotMinutes: 30, CoversPerSlot: 10},
	}, "t"); err != nil {
		t.Fatal(err)
	}
	sl, err := e.s.DayTimes(ctx, e.shop, "2026-12-17", 2)
	if err != nil {
		t.Fatal(err)
	}
	reason := map[string]string{}
	for _, s := range sl {
		if s.Bookable == nil {
			t.Fatalf("%s has no bookable flag", s.Time)
		}
		reason[s.Time] = s.Reason
	}
	if len(sl) != 12 { // 6 lunch + 6 dinner
		t.Fatalf("got %d times, want 12", len(sl))
	}
	for tm, want := range map[string]string{"12:00": "passed", "13:00": "passed", "13:30": "soon", "14:00": "", "14:30": "", "19:00": "", "21:30": ""} {
		if reason[tm] != want {
			t.Errorf("%s reason %q, want %q", tm, reason[tm], want)
		}
	}
	// A full time says so; a blocked day drops out of the day list.
	e.db.Exec(`UPDATE table_slot_inventory SET booked = capacity WHERE shop_id = ? AND slot_date = '2026-12-17' AND slot_time = '19:00'`, e.shop)
	sl, _ = e.s.DayTimes(ctx, e.shop, "2026-12-17", 2)
	for _, s := range sl {
		if s.Time == "19:00" && s.Reason != "full" {
			t.Errorf("19:00 reason %q, want full", s.Reason)
		}
	}
	days, _ := e.s.DayList(ctx, e.shop)
	if len(days) == 0 || days[0] != "2026-12-17" {
		t.Fatalf("day list %v should start today", days)
	}
	e.db.Exec(`UPDATE table_slot_inventory SET status = 'closed' WHERE shop_id = ? AND slot_date = '2026-12-17'`, e.shop)
	days, _ = e.s.DayList(ctx, e.shop)
	if len(days) == 0 || days[0] == "2026-12-17" {
		t.Fatalf("a blocked day must leave the list: %v", days)
	}
}

func TestToday_DayListDropsTodayAfterLastTime(t *testing.T) {
	e := mealsEnv(t)
	ctx := context.Background()
	ist := time.FixedZone("IST", 5*3600+1800)
	e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, 9, 0, 0, 0, ist) })
	if err := e.s.PutTemplates(ctx, e.shop, []Template{
		{MealPeriod: "dinner", DaysOfWeek: allDays, StartTime: "19:00", EndTime: "22:00", SlotMinutes: 30, CoversPerSlot: 10},
	}, "t"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		h     int
		today bool
	}{{18, true}, {21, true}, {22, false}} {
		e.s.SetClock(func() time.Time { return time.Date(2026, 12, 17, c.h, 0, 0, 0, ist) })
		d, _ := e.s.DayList(ctx, e.shop)
		if has := len(d) > 0 && d[0] == "2026-12-17"; has != c.today {
			t.Errorf("at %d:00 today listed = %v, want %v (%v)", c.h, has, c.today, d)
		}
	}
}
