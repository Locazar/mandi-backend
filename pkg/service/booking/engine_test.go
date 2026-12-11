package booking

import (
	"testing"
	"time"
)

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse %s: %v", s, err)
	}
	return v
}

func TestPercentile(t *testing.T) {
	samples := []int{10, 20, 30, 40, 50, 60, 70, 80, 90, 100}
	if got := Percentile(samples, 50); got != 50 {
		t.Fatalf("P50 = %d, want 50", got)
	}
	if got := Percentile(samples, 80); got != 80 {
		t.Fatalf("P80 = %d, want 80", got)
	}
	if got := Percentile(nil, 50); got != 0 {
		t.Fatalf("P50 of empty = %d, want 0", got)
	}
	// Unsorted input must still work.
	if got := Percentile([]int{30, 10, 20}, 100); got != 30 {
		t.Fatalf("P100 unsorted = %d, want 30", got)
	}
}

func TestEstimateDuration_FallbackWhenFewSamples(t *testing.T) {
	// 2 samples, minSamples 5 → fallback = menu(30) * 1.2 = 36.
	est := EstimateDuration([]int{25, 40}, 30, 5, 1.2, 50, 80)
	if est.P50 != 36 || est.P80 != 36 {
		t.Fatalf("fallback est = %+v, want {36,36}", est)
	}
}

func TestEstimateDuration_UsesSamplesWhenEnough(t *testing.T) {
	samples := []int{10, 20, 30, 40, 50}
	est := EstimateDuration(samples, 30, 5, 1.2, 50, 80)
	if est.P50 != 30 {
		t.Fatalf("P50 = %d, want 30", est.P50)
	}
	if est.P80 != 40 {
		t.Fatalf("P80 = %d, want 40", est.P80)
	}
}

func TestAppendSample_TrimsToHistory(t *testing.T) {
	s := []int{1, 2, 3}
	s = AppendSample(s, 4, 3)
	if len(s) != 3 || s[0] != 2 || s[2] != 4 {
		t.Fatalf("AppendSample trim = %v, want [2 3 4]", s)
	}
}

func TestSubtractIntervals(t *testing.T) {
	base := []Interval{{
		Start: mustTime(t, "2026-01-01T09:00:00Z"),
		End:   mustTime(t, "2026-01-01T17:00:00Z"),
	}}
	busy := []Interval{
		{Start: mustTime(t, "2026-01-01T12:00:00Z"), End: mustTime(t, "2026-01-01T13:00:00Z")}, // lunch
		{Start: mustTime(t, "2026-01-01T15:00:00Z"), End: mustTime(t, "2026-01-01T15:30:00Z")}, // a booking
	}
	free := SubtractIntervals(base, busy)
	if len(free) != 3 {
		t.Fatalf("free intervals = %d, want 3: %+v", len(free), free)
	}
	// First free block: 09:00–12:00.
	if !free[0].Start.Equal(base[0].Start) || !free[0].End.Equal(busy[0].Start) {
		t.Fatalf("first free block wrong: %+v", free[0])
	}
}

func TestGenerateSlots_RespectsDurationAndEarliest(t *testing.T) {
	free := []Interval{{
		Start: mustTime(t, "2026-01-01T09:00:00Z"),
		End:   mustTime(t, "2026-01-01T10:00:00Z"),
	}}
	// 30-min service, 15-min step, earliest 09:00.
	slots := GenerateSlots(free, 30*time.Minute, 15, mustTime(t, "2026-01-01T09:00:00Z"))
	// Valid starts where [t, t+30] fits in [09:00,10:00): 09:00, 09:15, 09:30.
	if len(slots) != 3 {
		t.Fatalf("slots = %d, want 3: %v", len(slots), slots)
	}
	if !slots[0].Equal(mustTime(t, "2026-01-01T09:00:00Z")) {
		t.Fatalf("first slot = %v, want 09:00", slots[0])
	}
	if !slots[2].Equal(mustTime(t, "2026-01-01T09:30:00Z")) {
		t.Fatalf("last slot = %v, want 09:30", slots[2])
	}
}

func TestGenerateSlots_EarliestExcludesEarlyStarts(t *testing.T) {
	free := []Interval{{
		Start: mustTime(t, "2026-01-01T09:00:00Z"),
		End:   mustTime(t, "2026-01-01T10:00:00Z"),
	}}
	slots := GenerateSlots(free, 30*time.Minute, 15, mustTime(t, "2026-01-01T09:20:00Z"))
	// Only 09:30 qualifies (>=09:20 and fits).
	if len(slots) != 1 || !slots[0].Equal(mustTime(t, "2026-01-01T09:30:00Z")) {
		t.Fatalf("slots = %v, want [09:30]", slots)
	}
}

func TestAbsorberBlocks(t *testing.T) {
	start := mustTime(t, "2026-01-01T09:00:00Z")
	end := mustTime(t, "2026-01-01T13:00:00Z")
	// 15-min blocks every 120 min → first at 11:00.
	blocks := AbsorberBlocks(start, end, 15, 120)
	if len(blocks) != 1 {
		t.Fatalf("blocks = %d, want 1: %+v", len(blocks), blocks)
	}
	if !blocks[0].Start.Equal(mustTime(t, "2026-01-01T11:00:00Z")) {
		t.Fatalf("absorber start = %v, want 11:00", blocks[0].Start)
	}
}

func TestWorkingInterval(t *testing.T) {
	date := mustTime(t, "2026-01-01T00:00:00Z")
	iv, ok := WorkingInterval(date, "09:00", "17:00", time.UTC)
	if !ok {
		t.Fatalf("WorkingInterval failed")
	}
	if iv.Start.Hour() != 9 || iv.End.Hour() != 17 {
		t.Fatalf("interval = %v..%v", iv.Start, iv.End)
	}
	if _, ok := WorkingInterval(date, "17:00", "09:00", time.UTC); ok {
		t.Fatalf("close before open should fail")
	}
	if _, ok := WorkingInterval(date, "bad", "17:00", time.UTC); ok {
		t.Fatalf("bad open time should fail")
	}
}

func TestClock(t *testing.T) {
	fixed := FixedClock{T: mustTime(t, "2026-01-01T09:00:00Z")}
	if !fixed.Now().Equal(mustTime(t, "2026-01-01T09:00:00Z")) {
		t.Fatalf("FixedClock.Now mismatch")
	}
	if (RealClock{}).Now().Location() != time.UTC {
		t.Fatalf("RealClock should return UTC")
	}
}
