//go:build integration

package handler

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
)

func TestShopFeaturesAdminOverHTTP(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS shop_details (id varchar(32) primary key, shop_name text, city text)`,
		`ALTER TABLE shop_details ADD COLUMN IF NOT EXISTS admin_id varchar(32)`,
		`CREATE TABLE IF NOT EXISTS subscription_plans (id varchar(32) primary key, name text)`,
		`CREATE TABLE IF NOT EXISTS user_subscriptions (id varchar(32) primary key, user_id varchar(32), plan_id varchar(32), is_active boolean, start_date timestamptz, end_date timestamptz)`,
		`CREATE TABLE IF NOT EXISTS booking_shop_types (shop_id varchar(32) NOT NULL, type_key varchar(40) NOT NULL, is_default boolean NOT NULL DEFAULT FALSE, updated_by varchar(64) NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT NOW(), PRIMARY KEY (shop_id, type_key))`,
	} {
		db.Exec(q)
	}
	down, _ := os.ReadFile("../../db/migrations/000082_shop_features.down.sql")
	up, _ := os.ReadFile("../../db/migrations/000082_shop_features.up.sql")
	db.Exec(string(down))
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatal(err)
	}
	shopfeatures.SetDefault(shopfeatures.New(db))
	t.Cleanup(func() { shopfeatures.SetDefault(nil) })

	n := time.Now().UnixNano()
	shop, plan := fmt.Sprintf("shp%d", n), fmt.Sprintf("pln%d", n)
	db.Exec(`INSERT INTO shop_details (id, admin_id, shop_name, city) VALUES (?,?,?,?)`, shop, fmt.Sprintf("adm%d", n), "Spice Hub", "Jaipur")
	db.Exec(`INSERT INTO subscription_plans (id, name) VALUES (?,?)`, plan, "Gold")
	db.Exec(`INSERT INTO booking_shop_types (shop_id, type_key) VALUES (?, 'RESTAURANT')`, shop) // Spice Hub is a restaurant

	h := NewShopFeaturesHandler()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userId", "admin1") })
	r.GET("/catalog", h.Catalog)
	r.GET("/shops", h.Shops)
	r.PUT("/shops/:shop_id/:key", h.SetShopFeature)
	r.GET("/plans", h.Plans)
	r.PUT("/plans/:plan_id", h.SetPlanFeatures)

	if code, res := call(r, "GET", "/catalog", nil, nil); code != 200 || len(res["data"].([]any)) != len(shopfeatures.Catalog) {
		t.Fatalf("catalog = %d %v", code, res)
	}
	// Off by default; switch on for the shop; clear it.
	code, res := call(r, "PUT", "/shops/"+shop+"/table_reviews", map[string]any{"enabled": true}, nil)
	st := res["data"].(map[string]any)
	if code != 200 || st["enabled"] != true || st["source"] != "admin" {
		t.Fatalf("switch on = %d %v", code, res)
	}
	code, res = call(r, "PUT", "/shops/"+shop+"/table_reviews", map[string]any{"enabled": nil}, nil)
	if st := res["data"].(map[string]any); code != 200 || st["enabled"] != false || st["override"] != nil {
		t.Fatalf("clear = %d %v", code, res)
	}
	if code, _ := call(r, "PUT", "/shops/"+shop+"/made_up", map[string]any{"enabled": true}, nil); code != 400 {
		t.Fatalf("unknown feature = %d", code)
	}
	// A plan includes a feature; unknown plan and feature are refused.
	if code, _ := call(r, "PUT", "/plans/"+plan, map[string]any{"features": []string{"table_billing"}}, nil); code != 200 {
		t.Fatalf("set plan features = %d", code)
	}
	if code, _ := call(r, "PUT", "/plans/no-such-plan", map[string]any{"features": []string{"table_billing"}}, nil); code != 404 {
		t.Fatalf("unknown plan = %d", code)
	}
	if code, _ := call(r, "PUT", "/plans/"+plan, map[string]any{"features": []string{"nope"}}, nil); code != 400 {
		t.Fatalf("unknown plan feature = %d", code)
	}
	code, res = call(r, "GET", "/plans", nil, nil)
	if code != 200 || res["data"].(map[string]any)[plan].([]any)[0] != "table_billing" {
		t.Fatalf("plans = %d %v", code, res)
	}
	code, res = call(r, "GET", "/shops?q="+shop, nil, nil)
	rows := res["data"].([]any)
	if code != 200 || len(rows) != 1 || rows[0].(map[string]any)["name"] != "Spice Hub" {
		t.Fatalf("shops = %d %v", code, res)
	}
}
