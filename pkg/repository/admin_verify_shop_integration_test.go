//go:build integration

package repository

import (
	"context"
	"os"
	"testing"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Runs the real VerifyShop UPDATE on a bare shop_details table holding only
// the columns it writes, in an empty throwaway database.
func TestIntegration_VerifyShop_BadgeAndLive(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	must := func(q string) {
		t.Helper()
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	must(`DROP TABLE IF EXISTS shop_details`)
	must(`CREATE TABLE shop_details (id varchar(32) primary key,
		shop_verification_status boolean not null default false,
		photo_shop_verification boolean, business_doc_verification boolean,
		identity_doc_verification boolean, address_proof_verification boolean,
		shop_status varchar(30), updated_at timestamptz)`)
	must(`INSERT INTO shop_details (id, shop_status) VALUES
		('shp_a','under_review'), ('shp_b','active'), ('shp_c','suspended')`)

	repo := &adminDatabase{DB: db}
	ctx := context.Background()
	read := func(id string) (verified bool, status string) {
		row := db.Raw(`SELECT shop_verification_status, shop_status FROM shop_details WHERE id = ?`, id).Row()
		if err := row.Scan(&verified, &status); err != nil {
			t.Fatal(err)
		}
		return
	}
	docs := func(id string) request.ShopVerification {
		return request.ShopVerification{ShopId: id, Photo_Shop_Verification: true, Address_Proof_Verification: true}
	}

	// Docs pass, admin says not verified: live without the badge.
	if err := repo.VerifyShop(ctx, docs("shp_a"), false, true); err != nil {
		t.Fatal(err)
	}
	if v, s := read("shp_a"); v || s != "active" {
		t.Fatalf("shp_a: verified=%v status=%s", v, s)
	}
	// Badge removed and docs failing: back to review.
	if err := repo.VerifyShop(ctx, request.ShopVerification{ShopId: "shp_b"}, false, false); err != nil {
		t.Fatal(err)
	}
	if v, s := read("shp_b"); v || s != "under_review" {
		t.Fatalf("shp_b: verified=%v status=%s", v, s)
	}
	// A suspended shop that is not live stays suspended.
	if err := repo.VerifyShop(ctx, request.ShopVerification{ShopId: "shp_c"}, false, false); err != nil {
		t.Fatal(err)
	}
	if _, s := read("shp_c"); s != "suspended" {
		t.Fatalf("shp_c: status=%s", s)
	}
	// Verified: badge on and live.
	if err := repo.VerifyShop(ctx, docs("shp_c"), true, true); err != nil {
		t.Fatal(err)
	}
	if v, s := read("shp_c"); !v || s != "active" {
		t.Fatalf("shp_c verified: verified=%v status=%s", v, s)
	}
	if err := repo.VerifyShop(ctx, docs("shp_missing"), true, true); err == nil {
		t.Fatal("missing shop must error")
	}
}
