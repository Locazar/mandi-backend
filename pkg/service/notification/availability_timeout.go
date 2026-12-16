package notification

import (
	"context"
	"fmt"
	"log"
	"time"

	"cloud.google.com/go/firestore"
	"google.golang.org/api/iterator"
)

// SweepAvailabilityTimeouts closes availability enquiries (see
// availability_enquiry.go) that the shop has not answered within timeout, by
// moving them to availability_timeout. The Firestore watcher then tells the
// customer ("the shop hasn't replied") like it does for any status change.
//
// It is safe to run repeatedly or late. Each document is updated only if it is
// still exactly as it was read (an update-time precondition), so an answer
// that lands at the same moment is never overwritten. It returns how many
// enquiries it timed out.
func SweepAvailabilityTimeouts(ctx context.Context, fs *firestore.Client, timeout time.Duration, now time.Time) (int, error) {
	if timeout <= 0 {
		return 0, nil
	}
	cutoff := now.Add(-timeout)
	iter := fs.Collection("enquiry").Where("status", "==", StatusPendingSellerAvailability).Documents(ctx)
	defer iter.Stop()

	timedOut := 0
	for {
		snap, err := iter.Next()
		if err == iterator.Done {
			return timedOut, nil
		}
		if err != nil {
			return timedOut, fmt.Errorf("list availability enquiries: %w", err)
		}
		if snap.UpdateTime.After(cutoff) {
			continue // still within the shop's time to answer
		}
		_, err = snap.Ref.Update(ctx, []firestore.Update{
			{Path: "status", Value: StatusAvailabilityTimeout},
			{Path: "availabilityTimedOutAt", Value: firestore.ServerTimestamp},
		}, firestore.LastUpdateTime(snap.UpdateTime))
		if err != nil {
			// The shop answered (or something else changed it) in the meantime:
			// leave it alone. Anything else is logged and the sweep carries on.
			if isPreconditionFailed(err) {
				continue
			}
			log.Printf("WARN availability timeout: %s: %v", snap.Ref.Path, err)
			continue
		}
		timedOut++
	}
}
