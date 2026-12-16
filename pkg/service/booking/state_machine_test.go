package booking

import (
	"testing"

	"github.com/rohit221990/mandi-backend/pkg/domain"
)

// TestStateMachineMatrix asserts every (from, to) pair: exactly the listed
// edges are allowed and everything else is refused.
func TestStateMachineMatrix(t *testing.T) {
	allowed := map[[2]domain.BookingStatus]bool{}
	for from, tos := range transitions {
		for _, to := range tos {
			allowed[[2]domain.BookingStatus{from, to}] = true
		}
	}
	want := []struct{ from, to domain.BookingStatus }{
		{domain.BookingRequested, domain.BookingConfirmed},
		{domain.BookingRequested, domain.BookingDeclined},
		{domain.BookingRequested, domain.BookingExpired},
		{domain.BookingRequested, domain.BookingCancelledByCustomer},
		{domain.BookingRequested, domain.BookingCancelledBySeller},
		{domain.BookingConfirmed, domain.BookingCheckedIn},
		{domain.BookingConfirmed, domain.BookingInService},
		{domain.BookingConfirmed, domain.BookingNoShow},
		{domain.BookingConfirmed, domain.BookingAutoReleased},
		{domain.BookingConfirmed, domain.BookingCancelledByCustomer},
		{domain.BookingConfirmed, domain.BookingCancelledLate},
		{domain.BookingConfirmed, domain.BookingCancelledBySeller},
		{domain.BookingCheckedIn, domain.BookingInService},
		{domain.BookingCheckedIn, domain.BookingNoShow},
		{domain.BookingCheckedIn, domain.BookingCancelledBySeller},
		{domain.BookingWaiting, domain.BookingInService},
		{domain.BookingWaiting, domain.BookingCancelledByCustomer},
		{domain.BookingWaiting, domain.BookingCancelledBySeller},
		{domain.BookingInService, domain.BookingCompleted},
		{domain.BookingInService, domain.BookingIncomplete},
		{domain.BookingInService, domain.BookingCancelledBySeller},
		{domain.BookingNoShow, domain.BookingConfirmed},
		{domain.BookingNoShow, domain.BookingCompleted},
	}
	for _, w := range want {
		if !CanTransition(w.from, w.to) {
			t.Errorf("%s -> %s should be allowed", w.from, w.to)
		}
	}
	if len(want) != len(allowed) {
		t.Errorf("matrix has %d edges, test lists %d", len(allowed), len(want))
	}
	// Every other pair must be refused.
	wantSet := map[[2]domain.BookingStatus]bool{}
	for _, w := range want {
		wantSet[[2]domain.BookingStatus{w.from, w.to}] = true
	}
	for _, from := range AllStatuses() {
		for _, to := range AllStatuses() {
			if !wantSet[[2]domain.BookingStatus{from, to}] && CanTransition(from, to) {
				t.Errorf("%s -> %s should be refused", from, to)
			}
		}
	}
}

func TestTerminalStatuses(t *testing.T) {
	for _, s := range []domain.BookingStatus{
		domain.BookingCompleted, domain.BookingIncomplete, domain.BookingDeclined, domain.BookingExpired,
		domain.BookingCancelledByCustomer, domain.BookingCancelledLate, domain.BookingCancelledBySeller,
		domain.BookingAutoReleased,
	} {
		if !IsTerminal(s) {
			t.Errorf("%s should be terminal", s)
		}
	}
	for _, s := range []domain.BookingStatus{domain.BookingRequested, domain.BookingConfirmed, domain.BookingCheckedIn, domain.BookingWaiting, domain.BookingInService, domain.BookingNoShow} {
		if IsTerminal(s) {
			t.Errorf("%s should not be terminal", s)
		}
	}
}

// TestHoldsSlotMatchesDatabase keeps the Go list in step with the status list
// in the exclusion constraints (migrations 000064 and 000068).
func TestHoldsSlotMatchesDatabase(t *testing.T) {
	holds := map[domain.BookingStatus]bool{
		domain.BookingRequested: true, domain.BookingConfirmed: true,
		domain.BookingCheckedIn: true, domain.BookingInService: true,
	}
	for _, s := range AllStatuses() {
		if HoldsSlot(s) != holds[s] {
			t.Errorf("HoldsSlot(%s) = %v", s, HoldsSlot(s))
		}
	}
}
