package booking

import "github.com/rohit221990/mandi-backend/pkg/domain"

// The booking status state machine. This is the single place that decides
// whether a booking may move from one status to another; every code path that
// changes a status goes through CanTransition.
//
// Wire names: REQUESTED is the rules doc's PENDING, CANCELLED_BY_SELLER is its
// CANCELLED_BY_BUSINESS. They are unchanged so deployed apps keep working.
//
// The two edges out of NO_SHOW (undo, and change to completed) carry time
// limits that CanTransition cannot see; the use case enforces them (see
// noShowChangeAllowed in the usecase package) and no other path may use them.
var transitions = map[domain.BookingStatus][]domain.BookingStatus{
	domain.BookingRequested: {
		domain.BookingConfirmed, domain.BookingDeclined, domain.BookingExpired,
		domain.BookingCancelledByCustomer, domain.BookingCancelledBySeller,
	},
	domain.BookingConfirmed: {
		domain.BookingCheckedIn, domain.BookingInService, domain.BookingNoShow,
		domain.BookingAutoReleased,
		domain.BookingCancelledByCustomer, domain.BookingCancelledLate, domain.BookingCancelledBySeller,
	},
	domain.BookingCheckedIn: {
		domain.BookingInService, domain.BookingNoShow, domain.BookingCancelledBySeller,
	},
	domain.BookingWaiting: {
		domain.BookingInService, domain.BookingCancelledByCustomer, domain.BookingCancelledBySeller,
	},
	domain.BookingInService: {
		domain.BookingCompleted, domain.BookingIncomplete, domain.BookingCancelledBySeller,
	},
	// A no-show can be undone (back to CONFIRMED) within the undo window, or
	// changed to COMPLETED within the change window.
	domain.BookingNoShow: {domain.BookingConfirmed, domain.BookingCompleted},
}

// CanTransition reports whether a booking may move from one status to another.
func CanTransition(from, to domain.BookingStatus) bool {
	for _, allowed := range transitions[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

// IsTerminal reports whether no further status change is possible.
func IsTerminal(s domain.BookingStatus) bool { return len(transitions[s]) == 0 }

// HoldsSlot reports whether a booking in this status still occupies its
// provider and equipment time. It mirrors the status list of the database
// exclusion constraints; keep the two in step.
func HoldsSlot(s domain.BookingStatus) bool {
	switch s {
	case domain.BookingRequested, domain.BookingConfirmed, domain.BookingCheckedIn, domain.BookingInService:
		return true
	}
	return false
}

// AllStatuses lists the 14 statuses the system knows (the doc's 13 plus the
// existing AUTO_RELEASED).
func AllStatuses() []domain.BookingStatus {
	return []domain.BookingStatus{
		domain.BookingRequested, domain.BookingConfirmed, domain.BookingDeclined, domain.BookingExpired,
		domain.BookingCheckedIn, domain.BookingWaiting, domain.BookingInService, domain.BookingCompleted,
		domain.BookingIncomplete, domain.BookingCancelledByCustomer, domain.BookingCancelledLate,
		domain.BookingCancelledBySeller, domain.BookingNoShow, domain.BookingAutoReleased,
	}
}
