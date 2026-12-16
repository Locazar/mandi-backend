package notification

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestIsPreconditionFailed(t *testing.T) {
	if !isPreconditionFailed(status.Error(codes.FailedPrecondition, "changed")) {
		t.Error("a changed document is a harmless skip")
	}
	if !isPreconditionFailed(status.Error(codes.Aborted, "contention")) {
		t.Error("an aborted write is a harmless skip")
	}
	for _, err := range []error{nil, errors.New("boom"), status.Error(codes.PermissionDenied, "no"), status.Error(codes.Unavailable, "down")} {
		if isPreconditionFailed(err) {
			t.Errorf("%v must not be silently skipped", err)
		}
	}
}

// A zero or negative timeout turns the sweep off without touching Firestore
// (the nil client would panic if it did).
func TestSweepAvailabilityTimeouts_DisabledDoesNothing(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Minute} {
		n, err := SweepAvailabilityTimeouts(context.Background(), nil, d, time.Now())
		if n != 0 || err != nil {
			t.Errorf("timeout %v: n=%d err=%v", d, n, err)
		}
	}
}
