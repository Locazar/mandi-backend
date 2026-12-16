package notification

import (
	"context"
	"log"
	"strings"
	"time"

	"cloud.google.com/go/firestore"
)

// normalizeMaxAge is how old an enquiry may be and still be rewritten.
const normalizeMaxAge = 2 * time.Minute

// TaxonomyLookup returns the enquiry mode ("availability" or "negotiation") of
// a product item, or ok=false when the item cannot be found.
type TaxonomyLookup func(ctx context.Context, productID string) (mode string, ok bool)

// NewAvailabilityNormalizer returns an OnCreate hook that turns a price
// enquiry for an availability-only item (Food & Dining) into an availability
// enquiry, whichever customer app created it. Old apps that still start every
// enquiry as pending_seller_price are covered too.
//
// Only a document that is still a brand-new price enquiry is touched, and the
// write carries the snapshot's update time as a precondition, so it never
// overwrites a change made in the meantime. On any doubt (no product id,
// unknown item, lookup error, write error) the document is left alone and the
// usual price-negotiation flow runs, so other departments are unaffected.
func NewAvailabilityNormalizer(lookup TaxonomyLookup) func(ctx context.Context, snap *firestore.DocumentSnapshot) bool {
	return func(ctx context.Context, snap *firestore.DocumentSnapshot) bool {
		if lookup == nil || snap == nil {
			return false
		}
		// The watcher replays every existing document when it starts; only a
		// genuinely new enquiry may be rewritten, never one already in progress.
		if time.Since(snap.CreateTime) > normalizeMaxAge {
			return false
		}
		data := snap.Data()
		if strings.TrimSpace(firstNonEmptyField(data, "status")) != "pending_seller_price" {
			return false
		}
		productID := strings.TrimSpace(firstNonEmptyField(data, "productId", "productItemId", "product_id", "product_item_id"))
		if productID == "" {
			return false
		}
		mode, ok := lookup(ctx, productID)
		if !ok || mode != "availability" {
			return false
		}
		_, err := snap.Ref.Update(ctx, []firestore.Update{
			{Path: "status", Value: StatusPendingSellerAvailability},
			{Path: "enquiryMode", Value: "availability"},
			{Path: "updatedAt", Value: firestore.ServerTimestamp},
		}, firestore.LastUpdateTime(snap.UpdateTime))
		if err != nil {
			log.Printf("WARN [availability normalizer]: enquiry %s left as price enquiry: %v", snap.Ref.ID, err)
			return false
		}
		return true
	}
}
