package booking

import (
	"testing"
	"time"
)

// Regression (shop with default slack settings): absorber blocks cut the day
// into ~2 hour pieces, and judging gaps inside each piece made every start but
// the first of each piece look "low priority", so customers saw one time every
// two hours. Gaps must be judged against the day without the slack blocks.
func TestClassifiedSlots_AbsorberBlocksDoNotHideStarts(t *testing.T) {
	day := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	open, closeT := day.Add(9*time.Hour), day.Add(21*time.Hour)
	dayFree := []Interval{{Start: open, End: closeT}}
	free := SubtractIntervals(dayFree, AbsorberBlocks(open, closeT, 15, 120))
	dur := 35 * time.Minute

	count := func(c []SlotCandidate) (normal int) {
		for _, s := range c {
			if !s.Low {
				normal++
			}
		}
		return
	}

	// Old behaviour: gaps judged inside the pieces -> only a handful normal.
	old := count(GenerateClassifiedSlots(free, dur, 15, day, dur))
	// Fixed: judged against the real free day -> almost every start is normal.
	fixed := count(GenerateClassifiedSlotsRef(free, dayFree, dur, 15, day, dur))

	if old > 10 {
		t.Fatalf("test no longer reproduces the bug: old=%d normal starts", old)
	}
	if fixed < 20 {
		t.Fatalf("want a start every 15 min (~40), got %d normal", fixed)
	}
}

func TestClassifiedSlots_RealGapsStillLowPriority(t *testing.T) {
	day := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	// A real booking leaves 9:00-9:50 free: a 35-min start at 9:15 strands 15
	// minutes before it, which is a genuine unbookable hole.
	free := []Interval{{Start: day.Add(9 * time.Hour), End: day.Add(9*time.Hour + 50*time.Minute)}}
	dur := 35 * time.Minute
	for _, s := range GenerateClassifiedSlotsRef(free, free, dur, 15, day, dur) {
		if s.Start.Equal(day.Add(9*time.Hour+15*time.Minute)) && !s.Low {
			t.Fatal("a start that strands a short gap must stay low priority")
		}
	}
}
