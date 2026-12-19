//go:build integration

package shoplink

import (
	"context"
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Uses a bare shop_details table with only the columns ForShop reads, so it
// runs against any empty throwaway database.
func TestIntegration_ForShop(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	must := func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	must(`DROP TABLE IF EXISTS shop_details`)
	must(`CREATE TABLE shop_details (id varchar(32) primary key, shop_name varchar(100), city varchar(50), shop_status varchar(30), whatsapp_share_link text)`)
	must(`INSERT INTO shop_details (id, shop_name, city, shop_status) VALUES
		('shp_a','Sharma General Store','Jaipur','active'),
		('shp_b','Gupta Sweets','Jaipur','active'),
		('shp_c','Gupta Sweets','Jaipur','active'),
		('shp_d','Gupta Sweets','Jaipur','pending'),
		('shp_e','Verma Tailors','Kota','pending'),
		('shp_f','Verma Tailors','Kota','under_review')`)
	s := New(db)
	ctx := context.Background()

	got, err := s.ForShop(ctx, "shp_a")
	if err != nil || got.URL != "https://locazar.in/shop/sharma-general-store-jaipur" || !got.ByName {
		t.Fatalf("unique name: %+v %v", got, err)
	}
	got, _ = s.ForShop(ctx, "shp_b")
	if got.ByName || got.URL != "https://locazar.in/shop/shp_b" {
		t.Fatalf("clash with an active shop must use the id: %+v", got)
	}
	got, _ = s.ForShop(ctx, "shp_e")
	if !got.ByName {
		t.Fatalf("a clash with a shop the website doesn't list is harmless: %+v", got)
	}
	// The admin-portal WhatsApp link wins, even over a name clash.
	must(`UPDATE shop_details SET whatsapp_share_link = 'locazar.in/shop/gupta-sweets-mi-road' WHERE id = 'shp_b'`)
	got, _ = s.ForShop(ctx, "shp_b")
	if !got.AdminSet || got.URL != "https://locazar.in/shop/gupta-sweets-mi-road" {
		t.Fatalf("admin link: %+v", got)
	}
	if _, err = s.ForShop(ctx, "shp_missing"); err != ErrNoShop {
		t.Fatalf("missing shop: %v", err)
	}
}
