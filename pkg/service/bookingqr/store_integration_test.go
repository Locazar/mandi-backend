//go:build integration

package bookingqr

import (
	"context"
	"os"
	"sync"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Needs an empty throwaway database (BOOKINGQR_TEST_DSN); creates minimal
// shop_details + qr_codes tables and the 000097 index.
func TestIntegration_GetOrCreateAndLookup(t *testing.T) {
	dsn := os.Getenv("BOOKINGQR_TEST_DSN")
	if dsn == "" {
		t.Skip("BOOKINGQR_TEST_DSN not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`DROP TABLE IF EXISTS qr_codes, shop_details`,
		`CREATE TABLE shop_details (id VARCHAR(32) PRIMARY KEY, shop_name TEXT, city TEXT, whatsapp_share_link TEXT, shop_status TEXT)`,
		`CREATE TABLE qr_codes (id VARCHAR(32) PRIMARY KEY, short_code VARCHAR(16) NOT NULL, title VARCHAR(150) NOT NULL DEFAULT '', target_url TEXT NOT NULL, is_active BOOLEAN NOT NULL DEFAULT TRUE, expires_at TIMESTAMPTZ, scan_count BIGINT NOT NULL DEFAULT 0, last_scanned_at TIMESTAMPTZ, created_by VARCHAR(32), created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), deleted_at TIMESTAMPTZ)`,
		`CREATE UNIQUE INDEX uidx_qr_codes_short_code ON qr_codes (short_code) WHERE deleted_at IS NULL`,
		`ALTER TABLE qr_codes ADD COLUMN IF NOT EXISTS shop_id VARCHAR(32) NULL`,
		`ALTER TABLE qr_codes ADD COLUMN IF NOT EXISTS kind VARCHAR(16) NOT NULL DEFAULT ''`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uidx_qr_codes_shop_kind ON qr_codes (shop_id, kind) WHERE shop_id IS NOT NULL AND deleted_at IS NULL`,
		`INSERT INTO shop_details (id, shop_name, city, shop_status) VALUES ('shp_1','Sharma Store','Jaipur','active')`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s := New(db)
	ctx := context.Background()

	var wg sync.WaitGroup
	codes := make([]string, 8)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			qr, err := s.GetOrCreate(ctx, "shp_1")
			if err != nil {
				t.Errorf("GetOrCreate: %v", err)
				return
			}
			codes[i] = qr.Code
		}(i)
	}
	wg.Wait()
	for _, c := range codes {
		if c == "" || c != codes[0] {
			t.Fatalf("concurrent calls returned different codes: %v", codes)
		}
	}
	var n int64
	db.Raw(`SELECT COUNT(*) FROM qr_codes WHERE shop_id='shp_1'`).Scan(&n)
	if n != 1 {
		t.Fatalf("want 1 row, got %d", n)
	}

	// The other kinds get their own codes, all resolving to the same shop.
	for _, k := range []string{KindShop, KindWalkIn} {
		a, err := s.GetOrCreateKind(ctx, "shp_1", k)
		if err != nil || a.Code == "" || a.Code == codes[0] {
			t.Fatalf("%s: %+v %v", k, a, err)
		}
		b, _ := s.GetOrCreateKind(ctx, "shp_1", k)
		if b.Code != a.Code {
			t.Fatalf("%s not stable", k)
		}
		r, err := s.Lookup(ctx, a.Code)
		if err != nil || r.ShopID != "shp_1" || r.Kind != k {
			t.Fatalf("%s lookup: %+v %v", k, r, err)
		}
	}
	db.Raw(`SELECT COUNT(*) FROM qr_codes WHERE shop_id='shp_1'`).Scan(&n)
	if n != 3 {
		t.Fatalf("want 3 rows (one per kind), got %d", n)
	}

	res, err := s.Lookup(ctx, codes[0])
	if err != nil || res.ShopID != "shp_1" || res.ShopName != "Sharma Store" || res.Slug == "" {
		t.Fatalf("lookup: %+v %v", res, err)
	}
	if _, err := s.Lookup(ctx, "nope1234"); err != ErrNotFound {
		t.Fatalf("unknown code: %v", err)
	}
	db.Exec(`UPDATE qr_codes SET is_active=false`)
	if _, err := s.Lookup(ctx, codes[0]); err != ErrNotFound {
		t.Fatalf("inactive: %v", err)
	}
	if _, err := s.GetOrCreate(ctx, "shp_missing"); err != ErrNoShop {
		t.Fatalf("missing shop: %v", err)
	}
}
