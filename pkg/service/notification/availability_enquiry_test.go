package notification

import (
	"strings"
	"testing"

	"github.com/rohit221990/mandi-backend/pkg/domain"
)

var availabilityStatuses = []string{
	StatusPendingSellerAvailability, StatusCompletedAvailable,
	StatusCompletedUnavailable, StatusAvailabilityTimeout,
}

func TestAvailabilityRecipients(t *testing.T) {
	cases := []struct {
		status           string
		wantUser, wantSl bool
	}{
		{StatusPendingSellerAvailability, false, true}, // new request: the seller
		{StatusCompletedAvailable, true, false},        // answer: the customer
		{StatusCompletedUnavailable, true, false},
		{StatusAvailabilityTimeout, true, false}, // silent shop: tell the customer
		{"  Pending_Seller_Availability ", false, true},
	}
	for _, tc := range cases {
		u, s, ok := availabilityRecipients(tc.status)
		if !ok || u != tc.wantUser || s != tc.wantSl {
			t.Errorf("%q: user=%v seller=%v ok=%v", tc.status, u, s, ok)
		}
	}
	for _, other := range []string{"", "pending_seller_price", "completed_rejected", "completed_accepted"} {
		if _, _, ok := availabilityRecipients(other); ok {
			t.Errorf("%q must not be treated as an availability status", other)
		}
	}
}

func TestAvailabilityMessage(t *testing.T) {
	for _, st := range availabilityStatuses {
		title, body, ok := availabilityMessage(st, "Paneer Tikka")
		if !ok || title == "" || !strings.Contains(body, "Paneer Tikka") {
			t.Errorf("%s: %q / %q / %v", st, title, body, ok)
		}
		// Never a price or negotiation word: this flow has none.
		for _, bad := range []string{"price", "offer", "deal", "negotiat", "Rs."} {
			if strings.Contains(strings.ToLower(title+" "+body), strings.ToLower(bad)) {
				t.Errorf("%s: copy mentions %q: %s / %s", st, bad, title, body)
			}
		}
	}
	// No product name: still reads naturally.
	_, body, _ := availabilityMessage(StatusPendingSellerAvailability, "  ")
	if !strings.Contains(body, "this item") {
		t.Errorf("body = %q", body)
	}
	if _, _, ok := availabilityMessage("pending_seller_price", "x"); ok {
		t.Error("a price status must fall through to the existing messages")
	}
}

// Every one of the three routing/message paths agrees.
func TestAvailabilityStatusesAreHandledByAllThreePaths(t *testing.T) {
	for _, st := range availabilityStatuses {
		wantU, wantS, _ := availabilityRecipients(st)

		// Server-side watcher.
		u, s := enquiryRecipientResolver(map[string]interface{}{"status": st})
		if u != wantU || s != wantS {
			t.Errorf("watcher %s: user=%v seller=%v", st, u, s)
		}
		// Cloud Function pipeline.
		u, s = resolveEnquiryRecipients(map[string]interface{}{"status": st})
		if u != wantU || s != wantS {
			t.Errorf("cloud function %s: user=%v seller=%v", st, u, s)
		}

		doc := map[string]interface{}{"status": st, "productName": "Veg Burger"}
		wTitle, wBody := enquiryMessageBuilder(doc, []WatchFieldChange{{Field: "status", NewValue: st}})
		pTitle, pBody := newPB().buildStatusNotification(domain.FieldChange{FieldName: "status", NewValue: st}, doc)
		if wTitle != pTitle || wBody != pBody {
			t.Errorf("%s: watcher says %q/%q but payload builder says %q/%q", st, wTitle, wBody, pTitle, pBody)
		}
		if !strings.Contains(wBody, "Veg Burger") {
			t.Errorf("%s: body %q does not name the item", st, wBody)
		}
	}
}

// Existing negotiation statuses are exactly as before.
func TestNegotiationStatusesUnchanged(t *testing.T) {
	u, s := enquiryRecipientResolver(map[string]interface{}{"status": "pending_seller_price"})
	if u || !s {
		t.Errorf("pending_seller_price: user=%v seller=%v", u, s)
	}
	u, s = enquiryRecipientResolver(map[string]interface{}{"status": "pending_customer_price"})
	if !u || s {
		t.Errorf("pending_customer_price: user=%v seller=%v", u, s)
	}
	title, _ := enquiryMessageBuilder(map[string]interface{}{"status": "pending_seller_price", "productName": "Sofa"},
		[]WatchFieldChange{{Field: "status", NewValue: "pending_seller_price"}})
	if title != "Price Request Pending" {
		t.Errorf("title = %q", title)
	}
}

// The seller's single write sets status and availability together; the push
// must come from the status, so the customer gets exactly one clear message.
func TestAvailabilityReplyUsesTheStatusNotTheAvailabilityField(t *testing.T) {
	doc := map[string]interface{}{"status": StatusCompletedAvailable, "availability": "available", "productName": "Dosa"}
	title, body := enquiryMessageBuilder(doc, []WatchFieldChange{
		{Field: "status", NewValue: StatusCompletedAvailable},
		{Field: "availability", NewValue: "available"},
	})
	if title != "Good news, it's available" || !strings.Contains(body, "Dosa") {
		t.Errorf("%q / %q", title, body)
	}
}
