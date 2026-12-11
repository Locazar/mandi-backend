package booking

import "time"

// Clock is an injectable time source so all time-dependent logic (availability,
// ETA, confirm/auto-release) is deterministically testable (spec §10).
type Clock interface {
	Now() time.Time
}

// RealClock returns the current wall-clock time in UTC.
type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now().UTC() }

// FixedClock returns a fixed instant — for tests.
type FixedClock struct{ T time.Time }

func (c FixedClock) Now() time.Time { return c.T }
