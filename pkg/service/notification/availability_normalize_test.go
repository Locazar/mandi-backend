package notification

import (
	"context"
	"testing"

	"cloud.google.com/go/firestore"
)

func TestNormalizerLeavesDocumentsAlone(t *testing.T) {
	called := false
	lookup := func(context.Context, string) (string, bool) { called = true; return "availability", true }
	n := NewAvailabilityNormalizer(lookup)

	// A snapshot with no create time looks ancient (e.g. replayed at startup).
	if n(context.Background(), &firestore.DocumentSnapshot{}) {
		t.Fatal("an old/empty document must not be rewritten")
	}
	if called {
		t.Fatal("lookup must not run for an old document")
	}
	if n(context.Background(), nil) {
		t.Fatal("nil snapshot must be ignored")
	}
	if NewAvailabilityNormalizer(nil)(context.Background(), &firestore.DocumentSnapshot{}) {
		t.Fatal("no lookup means no rewrite")
	}
}
