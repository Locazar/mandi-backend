package booking

import (
	"sort"
	"time"
)

// Interval is a half-open time range [Start, End).
type Interval struct {
	Start time.Time
	End   time.Time
}

func (iv Interval) valid() bool { return iv.End.After(iv.Start) }

// SubtractIntervals removes every `busy` interval from `base`, returning the
// remaining free intervals (sorted, non-overlapping). Used to turn working
// hours into free time by removing breaks, exceptions, active bookings and
// absorber blocks.
func SubtractIntervals(base []Interval, busy []Interval) []Interval {
	// Normalise busy: sort by start.
	b := append([]Interval(nil), busy...)
	sort.Slice(b, func(i, j int) bool { return b[i].Start.Before(b[j].Start) })

	var out []Interval
	for _, seg := range base {
		if !seg.valid() {
			continue
		}
		cursor := seg.Start
		for _, bz := range b {
			if !bz.valid() {
				continue
			}
			// No overlap with the remaining [cursor, seg.End).
			if !bz.End.After(cursor) || !bz.Start.Before(seg.End) {
				continue
			}
			if bz.Start.After(cursor) {
				out = append(out, Interval{Start: cursor, End: minTime(bz.Start, seg.End)})
			}
			if bz.End.After(cursor) {
				cursor = bz.End
			}
			if !cursor.Before(seg.End) {
				break
			}
		}
		if cursor.Before(seg.End) {
			out = append(out, Interval{Start: cursor, End: seg.End})
		}
	}
	return out
}

// GenerateSlots returns candidate start times stepping by stepMin within each
// free interval, emitting t only when [t, t+plannedDur] fits inside the
// interval and t >= earliest (spec §5.2). Steps are aligned to each interval's
// own start.
func GenerateSlots(free []Interval, plannedDur time.Duration, stepMin int, earliest time.Time) []time.Time {
	if stepMin <= 0 || plannedDur <= 0 {
		return nil
	}
	step := time.Duration(stepMin) * time.Minute
	var slots []time.Time
	for _, iv := range free {
		if !iv.valid() {
			continue
		}
		for t := iv.Start; !t.Add(plannedDur).After(iv.End); t = t.Add(step) {
			if t.Before(earliest) {
				continue
			}
			slots = append(slots, t)
		}
	}
	return slots
}

// AbsorberBlocks returns blocks of absorberBlockMin spaced absorberEveryMin
// apart within [start, end), to be subtracted from free time when slack.mode is
// ABSORBER_BLOCKS. The first block begins one absorberEveryMin into the window.
func AbsorberBlocks(start, end time.Time, blockMin, everyMin int) []Interval {
	if blockMin <= 0 || everyMin <= 0 || !end.After(start) {
		return nil
	}
	block := time.Duration(blockMin) * time.Minute
	every := time.Duration(everyMin) * time.Minute
	var out []Interval
	for t := start.Add(every); t.Add(block).Before(end) || t.Add(block).Equal(end); t = t.Add(every) {
		out = append(out, Interval{Start: t, End: t.Add(block)})
	}
	return out
}

// WorkingInterval converts an "HH:mm"–"HH:mm" rule on a given local date into a
// concrete Interval in loc's zone. Returns ok=false if either time fails to
// parse or close is not after open.
func WorkingInterval(date time.Time, open, close string, loc *time.Location) (Interval, bool) {
	oh, om, ok1 := parseHHMM(open)
	ch, cm, ok2 := parseHHMM(close)
	if !ok1 || !ok2 {
		return Interval{}, false
	}
	y, mo, d := date.Date()
	start := time.Date(y, mo, d, oh, om, 0, 0, loc)
	endT := time.Date(y, mo, d, ch, cm, 0, 0, loc)
	if !endT.After(start) {
		return Interval{}, false
	}
	return Interval{Start: start, End: endT}, true
}

func parseHHMM(s string) (h, m int, ok bool) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
