//go:build integration

package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repointerfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// setupBookingDB opens a connection and (re)creates just the booking schema plus
// the minimal referenced tables. It deliberately does NOT run the full migration
// chain — this keeps the booking concurrency test independent of unrelated
// migrations — but it applies the real 000064 migration, so the actual
// btree_gist exclusion constraint is exercised.
func setupBookingDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "host=localhost user=postgres dbname=mandi_test port=5432 password=postgres sslmode=disable"
	}
	gormDB, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("setupBookingDB: open: %v", err)
	}

	// Minimal prerequisite tables the booking migration's FKs reference.
	must(t, gormDB, `CREATE TABLE IF NOT EXISTS admins (id varchar(32) primary key, status varchar(50))`)
	must(t, gormDB, `CREATE TABLE IF NOT EXISTS shop_details (id varchar(32) primary key, admin_id varchar(32), shop_name varchar(100))`)
	must(t, gormDB, `CREATE TABLE IF NOT EXISTS sub_categories (id varchar(32) primary key, category_id varchar(32))`)

	// Reset the booking schema: every migration down (newest first, errors
	// ignored: tables may not exist yet), then every migration up, so the real
	// constraints and columns are exercised.
	migrations := []string{"000064_booking_core", "000065_booking_cancel_reason", "000066_booking_visit_feedback", "000067_booking_blocks", "000068_booking_rules_phase1", "000069_booking_rules_phase2", "000070_booking_rules_phase3", "000072_service_slot_step"}
	for i := len(migrations) - 1; i >= 0; i-- {
		if down, err := os.ReadFile("../db/migrations/" + migrations[i] + ".down.sql"); err == nil {
			gormDB.Exec(string(down))
		}
	}
	for _, m := range migrations {
		up, err := os.ReadFile("../db/migrations/" + m + ".up.sql")
		if err != nil {
			t.Fatalf("read %s: %v", m, err)
		}
		if err := gormDB.Exec(string(up)).Error; err != nil {
			t.Fatalf("apply %s: %v", m, err)
		}
	}
	return gormDB
}

func must(t *testing.T, db *gorm.DB, sql string) {
	t.Helper()
	if err := db.Exec(sql).Error; err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// TestIntegration_Booking_NoDoubleBooking is the spec §10 concurrency test:
// N goroutines race to create a booking on the SAME resource for an OVERLAPPING
// time window; exactly one must succeed and every other must get ErrBookingOverlap.
func TestIntegration_Booking_NoDoubleBooking(t *testing.T) {
	gormDB := setupBookingDB(t)
	ctx := context.Background()

	adminID := uniqueID("adm", "bkg")
	shopID := uniqueID("shp", "bkg")
	resourceID := uniqueID("bres", "bkg")

	must(t, gormDB, `INSERT INTO admins (id, status) VALUES ('`+adminID+`','active')`)
	if err := gormDB.Exec(`INSERT INTO shop_details (id, admin_id, shop_name) VALUES (?, ?, 'Test Salon')`, shopID, adminID).Error; err != nil {
		t.Fatalf("seed shop: %v", err)
	}
	t.Cleanup(func() {
		gormDB.Exec(`DELETE FROM bookings WHERE shop_id = ?`, shopID)
		gormDB.Exec(`DELETE FROM shop_details WHERE id = ?`, shopID)
		gormDB.Exec(`DELETE FROM admins WHERE id = ?`, adminID)
	})

	repo := NewBookingRepository(gormDB)

	start := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	end := start.Add(30 * time.Minute)

	const n = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	var successes, overlaps, others int

	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s, e := start, end
			rid := resourceID
			b := &domain.Booking{
				Code:       fmt.Sprintf("race%02d", i), // unique per goroutine
				ShopID:     shopID,
				ServiceIDs: []string{"bsvc_x"},
				ResourceID: &rid,
				Mode:       domain.BookingModeSlot,
				Source:     domain.BookingSourceWeb,
				Status:     domain.BookingConfirmed,
				StartAt:    &s,
				EndAt:      &e,
			}
			err := repo.CreateBooking(ctx, b)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case isOverlapErr(err):
				overlaps++
			default:
				others++
				t.Logf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()

	if successes != 1 {
		t.Fatalf("expected exactly 1 success, got %d (overlaps=%d others=%d)", successes, overlaps, others)
	}
	if overlaps != n-1 {
		t.Fatalf("expected %d overlap rejections, got %d (others=%d)", n-1, overlaps, others)
	}
}

// TestIntegration_Booking_TokenSequence verifies token numbers increment per
// shop+date.
func TestIntegration_Booking_TokenSequence(t *testing.T) {
	gormDB := setupBookingDB(t)
	ctx := context.Background()

	adminID := uniqueID("adm", "tok")
	shopID := uniqueID("shp", "tok")
	must(t, gormDB, `INSERT INTO admins (id, status) VALUES ('`+adminID+`','active')`)
	gormDB.Exec(`INSERT INTO shop_details (id, admin_id, shop_name) VALUES (?, ?, 'Q')`, shopID, adminID)
	t.Cleanup(func() {
		gormDB.Exec(`DELETE FROM bookings WHERE shop_id = ?`, shopID)
		gormDB.Exec(`DELETE FROM shop_details WHERE id = ?`, shopID)
		gormDB.Exec(`DELETE FROM admins WHERE id = ?`, adminID)
	})

	repo := NewBookingRepository(gormDB)
	day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	n1, err := repo.NextTokenNumber(ctx, shopID, day)
	if err != nil || n1 != 1 {
		t.Fatalf("first token = %d err=%v, want 1", n1, err)
	}

	num := 1
	qd := day
	b := &domain.Booking{
		Code: fmt.Sprintf("tk%d", time.Now().UnixNano()%100000), ShopID: shopID, Mode: domain.BookingModeToken,
		ServiceIDs: []string{"bsvc_x"},
		Source:     domain.BookingSourceWeb, Status: domain.BookingConfirmed,
		TokenNumber: &num, QueueDate: &qd,
	}
	if err := repo.CreateBooking(ctx, b); err != nil {
		t.Fatalf("create token booking: %v", err)
	}
	n2, err := repo.NextTokenNumber(ctx, shopID, day)
	if err != nil || n2 != 2 {
		t.Fatalf("second token = %d err=%v, want 2", n2, err)
	}
}

// TestIntegration_Booking_DuplicateTokenRejected proves the uidx_bookings_queue
// unique index rejects a second booking with the same (shop, day, token_number)
// — the DB guarantee the CreateToken retry loop relies on.
func TestIntegration_Booking_DuplicateTokenRejected(t *testing.T) {
	gormDB := setupBookingDB(t)
	ctx := context.Background()

	adminID := uniqueID("adm", "dup")
	shopID := uniqueID("shp", "dup")
	must(t, gormDB, `INSERT INTO admins (id, status) VALUES ('`+adminID+`','active')`)
	gormDB.Exec(`INSERT INTO shop_details (id, admin_id, shop_name) VALUES (?, ?, 'Q')`, shopID, adminID)
	t.Cleanup(func() {
		gormDB.Exec(`DELETE FROM bookings WHERE shop_id = ?`, shopID)
		gormDB.Exec(`DELETE FROM shop_details WHERE id = ?`, shopID)
		gormDB.Exec(`DELETE FROM admins WHERE id = ?`, adminID)
	})

	repo := NewBookingRepository(gormDB)
	num := 1
	qd := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	mk := func(code string) *domain.Booking {
		n := num
		d := qd
		return &domain.Booking{
			Code: code, ShopID: shopID, ServiceIDs: []string{"bsvc_x"},
			Mode: domain.BookingModeToken, Source: domain.BookingSourceWeb,
			Status: domain.BookingConfirmed, TokenNumber: &n, QueueDate: &d,
		}
	}
	if err := repo.CreateBooking(ctx, mk("tokA")); err != nil {
		t.Fatalf("first token insert failed: %v", err)
	}
	err := repo.CreateBooking(ctx, mk("tokB"))
	var dup repointerfaces.ErrBookingDuplicate
	if !errors.As(err, &dup) {
		t.Fatalf("second same-token insert err = %v, want ErrBookingDuplicate", err)
	}
}

func isOverlapErr(err error) bool {
	var overlap repointerfaces.ErrBookingOverlap
	return errors.As(err, &overlap)
}
