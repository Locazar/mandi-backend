package notification

import (
	"fmt"
	"strings"
)

// Availability-only enquiries (e.g. Food & Dining): the customer asks whether
// an item is available — no price, no negotiation — and the seller answers
// "available" or "not available". They use their own statuses on the same
// Firestore "enquiry" document so the price-negotiation flow is untouched.
//
//	pending_seller_availability → customer asked, the seller owes an answer
//	completed_available         → the seller said it is available
//	completed_unavailable       → the seller said it is not available
//	availability_timeout        → the seller did not answer in time
//
// This is the single definition used by every routing and message path
// (server watcher, Cloud Function recipients, payload builder), so they cannot
// drift apart.
const (
	StatusPendingSellerAvailability = "pending_seller_availability"
	StatusCompletedAvailable        = "completed_available"
	StatusCompletedUnavailable      = "completed_unavailable"
	StatusAvailabilityTimeout       = "availability_timeout"
)

// availabilityRecipients routes an availability status: the seller is told of a
// new request; the customer is told of the answer or a timeout. ok is false for
// any other status.
func availabilityRecipients(status string) (notifyUser, notifySeller, ok bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case StatusPendingSellerAvailability:
		return false, true, true
	case StatusCompletedAvailable, StatusCompletedUnavailable, StatusAvailabilityTimeout:
		return true, false, true
	}
	return false, false, false
}

// availabilityMessage is the push text for an availability status. ok is false
// for any other status. productName may be empty.
func availabilityMessage(status, productName string) (title, body string, ok bool) {
	name := strings.TrimSpace(productName)
	if name == "" {
		name = "this item"
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case StatusPendingSellerAvailability:
		return "Availability request",
			fmt.Sprintf("A customer asked if %s is available. Reply Available or Not available.", name), true
	case StatusCompletedAvailable:
		return "Good news, it's available",
			fmt.Sprintf("The shop says %s is available. You can call or visit the shop now.", name), true
	case StatusCompletedUnavailable:
		return "Not available right now",
			fmt.Sprintf("Sorry, the shop says %s isn't available right now.", name), true
	case StatusAvailabilityTimeout:
		return "The shop hasn't replied",
			fmt.Sprintf("The shop didn't reply about %s in time. You can ask again later or call the shop.", name), true
	}
	return "", "", false
}
