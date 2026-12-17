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
