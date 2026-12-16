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

// SlotCandidate is a possible start time and whether it is LOW_PRIORITY.
type SlotCandidate struct {
	Start time.Time
	// Low is true when taking this start would leave a gap shorter than the
	// shortest service the shop sells (before it or after it), a hole nobody
	// could book. Starts at the edge of a free block leave no gap and are
	// normal.
	Low bool
}

// GenerateClassifiedSlots is GenerateSlots plus the LOW_PRIORITY rule.
// shortest is the shortest service (with buffer) the shop sells; zero turns
// the rule off.
func GenerateClassifiedSlots(free []Interval, plannedDur time.Duration, stepMin int, earliest time.Time, shortest time.Duration) []SlotCandidate {
	return GenerateClassifiedSlotsRef(free, nil, plannedDur, stepMin, earliest, shortest)
}

// GenerateClassifiedSlotsRef is GenerateClassifiedSlots, where the gap before
// and after a start is measured against ref (the free time WITHOUT the
// deliberate slack blocks) rather than free. Slack/absorber blocks are held
// back on purpose, not real bookings, so the pieces they cut the day into must
// not make every start inside them look like it leaves an unbookable hole.
// A nil or non-matching ref falls back to free.
func GenerateClassifiedSlotsRef(free, ref []Interval, plannedDur time.Duration, stepMin int, earliest time.Time, shortest time.Duration) []SlotCandidate {
	if stepMin <= 0 || plannedDur <= 0 {
		return nil
	}
	step := time.Duration(stepMin) * time.Minute
	var out []SlotCandidate
	for _, iv := range free {
		if !iv.valid() {
			continue
		}
		for t := iv.Start; !t.Add(plannedDur).After(iv.End); t = t.Add(step) {
			if t.Before(earliest) {
				continue
			}
			span := iv
			for _, r := range ref {
				if r.valid() && !t.Before(r.Start) && !t.Add(plannedDur).After(r.End) {
					span = r
					break
				}
			}
			before := t.Sub(span.Start)
			after := span.End.Sub(t.Add(plannedDur))
			low := shortest > 0 && ((before > 0 && before < shortest) || (after > 0 && after < shortest))
			out = append(out, SlotCandidate{Start: t, Low: low})
		}
	}
	return out
}
