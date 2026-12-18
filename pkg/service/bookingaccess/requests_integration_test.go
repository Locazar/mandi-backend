//go:build integration

package bookingaccess

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// requestsDB is testDB plus the requests table (000090) and a phone column.
func requestsDB(t *testing.T) *Store {
	t.Helper()
	db := testDB(t)
	for _, q := range []string{
		`ALTER TABLE shop_details ADD COLUMN IF NOT EXISTS phone varchar(50)`,
		`UPDATE shop_details SET phone = '9800000001' WHERE id = 'new'`,
		`DROP TABLE IF EXISTS booking_access_requests`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	up, err := os.ReadFile("../../db/migrations/000090_booking_access_requests.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatal(err)
	}
	// Running the migration twice must be harmless.
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatalf("migration is not re-runnable: %v", err)
	}
	return New(db)
}

func TestIntegration_AccessRequests(t *testing.T) {
	s := requestsDB(t)
	ctx := context.Background()

	// Never asked.
	if r, err := s.LatestRequest(ctx, "new"); err != nil || r != nil {
		t.Fatalf("no request yet: got %+v, %v", r, err)
	}

	// A shop that already has booking can't ask.
	if _, _, err := s.CreateRequest(ctx, "old", ""); !errors.Is(err, ErrAlreadyAllowed) {
		t.Fatalf("enabled shop asking: want ErrAlreadyAllowed, got %v", err)
	}

	// First ask creates a pending request; the note is trimmed and capped.
	long := "  " + strings.Repeat("x", 800) + "  "
	r1, created, err := s.CreateRequest(ctx, "new", long)
	if err != nil || !created || r1.Status != RequestPending {
		t.Fatalf("first request: %+v created=%v err=%v", r1, created, err)
	}
	if len([]rune(r1.Note)) != maxNoteLen {
		t.Errorf("note should be capped at %d, got %d", maxNoteLen, len([]rune(r1.Note)))
	}

	// Asking again while pending returns the same request (no duplicate).
	r2, created, err := s.CreateRequest(ctx, "new", "again")
	if err != nil || created || r2.ID != r1.ID {
		t.Fatalf("repeat ask: %+v created=%v err=%v (want same id %d)", r2, created, err, r1.ID)
	}

	// The admin list shows it with the shop's details, and the pending count.
	rows, total, err := s.ListRequests(ctx, RequestFilter{Status: RequestPending})
	if err != nil || total != 1 || len(rows) != 1 {
		t.Fatalf("pending list: %d rows, total %d, err %v", len(rows), total, err)
	}
	if rows[0].ShopName != "New Salon" || rows[0].City != "Delhi" || rows[0].Phone != "9800000001" || rows[0].Allowed {
		t.Errorf("row details wrong: %+v", rows[0])
	}
	if n, _ := s.PendingCount(ctx); n != 1 {
		t.Errorf("pending count = %d, want 1", n)
	}

	// Decline: the shop stays off; deciding twice is refused.
	d, err := s.DecideRequest(ctx, r1.ID, false, "  Please add your services first.  ", "admin1", []string{"SALON"})
	if err != nil || d.Status != RequestDeclined || d.AdminNote != "Please add your services first." || d.DecidedAt == nil {
		t.Fatalf("decline: %+v %v", d, err)
	}
	if s.Allowed(ctx, "new") {
		t.Error("a declined shop must stay off")
	}
	if _, err := s.DecideRequest(ctx, r1.ID, true, "", "admin1", nil); !errors.Is(err, ErrRequestDecided) {
		t.Errorf("deciding twice: want ErrRequestDecided, got %v", err)
	}
	if _, err := s.DecideRequest(ctx, 999999, true, "", "admin1", nil); !errors.Is(err, ErrRequestNotFound) {
		t.Errorf("unknown id: want ErrRequestNotFound, got %v", err)
	}

	// After a decline the seller can ask again; approving switches booking on
	// straight away (cache cleared) and sets the types.
	r3, created, err := s.CreateRequest(ctx, "new", "Ready now")
	if err != nil || !created || r3.ID == r1.ID {
		t.Fatalf("ask again after decline: %+v created=%v err=%v", r3, created, err)
	}
	_ = s.Allowed(ctx, "new") // warm the cache with "off"
	a, err := s.DecideRequest(ctx, r3.ID, true, "", "admin1", []string{"salon", "OTHERS"})
	if err != nil || a.Status != RequestApproved {
		t.Fatalf("approve: %+v %v", a, err)
	}
	if !s.Allowed(ctx, "new") {
		t.Error("an approved shop must be on immediately")
	}
	types, _, err := s.ShopTypes(ctx, "new")
	if err != nil || len(types) != 2 {
		t.Errorf("approved types: %+v %v", types, err)
	}

	// Approved shop can't ask again; the latest request is the approved one.
	if _, _, err := s.CreateRequest(ctx, "new", ""); !errors.Is(err, ErrAlreadyAllowed) {
		t.Errorf("approved shop asking again: want ErrAlreadyAllowed, got %v", err)
	}
	if l, _ := s.LatestRequest(ctx, "new"); l == nil || l.ID != r3.ID {
		t.Errorf("latest request should be the approved one, got %+v", l)
	}

	// Unknown types: access still on, error reported.
	r4, _, err := s.CreateRequest(ctx, "third", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideRequest(ctx, r4.ID, true, "", "admin1", []string{"NOPE"}); !errors.Is(err, ErrInvalidType) {
		t.Errorf("bad type: want ErrInvalidType, got %v", err)
	}
	if !s.Allowed(ctx, "third") {
		t.Error("access is switched on even when the types are rejected")
	}

	// All-status list puts nothing pending first now, and counts everything.
	if _, total, _ := s.ListRequests(ctx, RequestFilter{}); total != 3 {
		t.Errorf("all requests total = %d, want 3", total)
	}
	if n, _ := s.PendingCount(ctx); n != 0 {
		t.Errorf("pending count = %d, want 0", n)
	}
}
