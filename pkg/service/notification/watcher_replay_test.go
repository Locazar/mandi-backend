package notification

import (
	"testing"
	"time"
)

func TestIsReplayedDocument(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		initial bool
		added   bool
		created time.Time
		want    bool
	}{
		{"old enquiry listed on restart is skipped", true, true, now.Add(-3 * time.Hour), true},
		{"enquiry created during the restart still notifies", true, true, now.Add(-90 * time.Second), false},
		{"just past the window is skipped", true, true, now.Add(-replayMaxAge - time.Second), true},
		{"missing create time is skipped", true, true, time.Time{}, true},
		{"new enquiry after start notifies even if clock-skewed old", false, true, now.Add(-3 * time.Hour), false},
		{"status change after start notifies", false, false, now.Add(-30 * 24 * time.Hour), false},
		{"modified in first snapshot is not a replay", true, false, now.Add(-3 * time.Hour), false},
	}
	for _, c := range cases {
		if got := isReplayedDocument(c.initial, c.added, c.created, now); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
