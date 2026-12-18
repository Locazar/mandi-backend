//go:build integration

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingaccess"
	"github.com/rohit221990/mandi-backend/pkg/service/servicetypes"
	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// stAdmin is a stand-in for the booking admin use case: it maps an admin to a
// shop, keeps the services "saved", and counts the calls the handler makes.
type stAdmin struct {
	interfaces.BookingAdminUseCase
	shops    map[string]string
	services map[string][]domain.BookingService
	enabled  []interfaces.EnableServiceInput
	lists    atomic.Int32
}

func (a *stAdmin) ShopIDForAdmin(_ context.Context, id string) (string, error) {
	return a.shops[id], nil
}
func (a *stAdmin) ListServices(_ context.Context, shop string, _ bool) ([]domain.BookingService, error) {
	a.lists.Add(1)
	return a.services[shop], nil
}
func (a *stAdmin) ListBookableSubCategories(context.Context, string) ([]interfaces.BookableSubCategory, error) {
	return nil, nil
}
func (a *stAdmin) EnableService(_ context.Context, in interfaces.EnableServiceInput) (*domain.BookingService, error) {
	a.enabled = append(a.enabled, in)
	s := domain.BookingService{ID: "svc_" + in.SubCategoryID, ShopID: in.ShopID, SubCategoryID: in.SubCategoryID,
		Name: in.Name, Mode: in.Mode, MenuDurationMin: in.MenuDurationMin, Active: in.Active}
	a.services[in.ShopID] = []domain.BookingService{s}
	return &s, nil
}

func TestServiceTypesHTTP(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	root, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	root.Exec(`DROP SCHEMA IF EXISTS st_http CASCADE`)
	root.Exec(`CREATE SCHEMA st_http`)
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := gorm.Open(postgres.Open(dsn+sep+"search_path=st_http"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(`DROP SCHEMA IF EXISTS st_http CASCADE`) })

	schema := `
	CREATE TABLE departments (id varchar(32) primary key, name text, sort_order int default 0);
	CREATE TABLE categories (id varchar(32) primary key, name text, sort_order int default 0);
	CREATE TABLE sub_categories (id varchar(32) primary key, department_id varchar(32) not null, category_id varchar(32) not null,
		name varchar(50) not null, sort_order int not null default 0, is_active boolean not null default true, image_url text, icon varchar(255));
	CREATE TABLE shop_details (id varchar(32) primary key, admin_id varchar(32));
	CREATE TABLE shop_departments (id varchar(32) primary key, admin_id varchar(32) not null, shop_id varchar(32) not null,
		department_id varchar(32) not null, category_id varchar(32) not null, sub_category_id varchar(32) not null,
		created_at timestamptz not null default now(), updated_at timestamptz not null default now());
	CREATE UNIQUE INDEX uidx_sd ON shop_departments (shop_id, department_id, category_id, sub_category_id);
	CREATE TABLE shop_feature_overrides (shop_id varchar(32), feature_key text, enabled boolean);
	CREATE TABLE user_subscriptions (user_id varchar(32), plan_id varchar(32), is_active boolean, start_date timestamptz, end_date timestamptz);
	CREATE TABLE plan_feature_entitlements (plan_id varchar(32), feature_key text);
	INSERT INTO departments VALUES ('d1','Beauty',1);
	INSERT INTO categories VALUES ('c1','Hair',1);
	INSERT INTO sub_categories (id, department_id, category_id, name) VALUES ('s_cut','d1','c1','Haircut'), ('s_shirt','d1','c1','Shirt');
	INSERT INTO shop_details VALUES ('shopOff','aOff'), ('shopOn','aOn'), ('shopPlan','aPlan');
	INSERT INTO shop_feature_overrides VALUES ('shopOn','services_standalone',true);
	INSERT INTO user_subscriptions VALUES ('aPlan','planPro',true, now() - interval '1 day', now() + interval '30 days');
	INSERT INTO plan_feature_entitlements VALUES ('planPro','services_standalone');`
	if err := db.Exec(schema).Error; err != nil {
		t.Fatal(err)
	}
	up, _ := os.ReadFile("../../db/migrations/000087_service_kind.up.sql")
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatal(err)
	}
	db.Exec(`UPDATE sub_categories SET kind = 'service' WHERE id = 's_cut'`)

	shopfeatures.SetDefault(shopfeatures.New(db))
	t.Cleanup(func() { shopfeatures.SetDefault(nil) })

	adm := &stAdmin{
		shops:    map[string]string{"aOff": "shopOff", "aOn": "shopOn", "aPlan": "shopPlan"},
		services: map[string][]domain.BookingService{},
	}
	types := servicetypes.New(db)
	h := NewServiceTypeHandler(types, adm, bookingaccess.New(nil), nil)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	as := func(c *gin.Context) { c.Set("userId", c.GetHeader("X-Admin")) }
	r.GET("/seller/service-types", as, h.List)
	r.POST("/seller/service-types/:sub_category_id", as, h.Add)
	r.GET("/admin/service-types", h.AdminList)
	r.PUT("/admin/service-types/:sub_category_id", h.AdminSetKind)

	do := func(method, path, who string, body any) (int, map[string]any) {
		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rd)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Admin", who)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	errCode := func(out map[string]any) string {
		e, _ := out["error"].(map[string]any)
		s, _ := e["code"].(string)
		return s
	}

	// A shop without the feature sees no list and cannot add: a locked state.
	code, out := do("GET", "/seller/service-types", "aOff", nil)
	data := out["data"].(map[string]any)
	if code != 200 || data["feature_enabled"] != false || len(data["types"].([]any)) != 0 {
		t.Fatalf("locked list: %d %v", code, out)
	}
	if code, out := do("POST", "/seller/service-types/s_cut", "aOff", map[string]any{}); code != 403 || errCode(out) != "FEATURE_DISABLED" {
		t.Fatalf("locked add: %d %v", code, out)
	}
	if len(adm.enabled) != 0 {
		t.Fatal("a locked shop must not create a service")
	}

	// A shop that has it through its plan, and one the admin switched on.
	for _, who := range []string{"aOn", "aPlan"} {
		code, out = do("GET", "/seller/service-types", who, nil)
		data = out["data"].(map[string]any)
		ts := data["types"].([]any)
		if code != 200 || data["feature_enabled"] != true || len(ts) != 1 || ts[0].(map[string]any)["name"] != "Haircut" || ts[0].(map[string]any)["added"] != false {
			t.Fatalf("%s list: %d %v", who, code, out)
		}
	}

	// Adding: unknown type, a product, and bad numbers are refused.
	if code, out := do("POST", "/seller/service-types/nope", "aOn", map[string]any{}); code != 404 {
		t.Fatalf("unknown: %d %v", code, out)
	}
	if code, _ := do("POST", "/seller/service-types/s_shirt", "aOn", map[string]any{}); code != 404 {
		t.Fatalf("a product is not a service: %d", code)
	}
	for _, bad := range []map[string]any{{"menu_duration_min": 2}, {"menu_duration_min": 5000}, {"price_minor": -1}, {"mode": "WHATEVER"}} {
		if code, _ := do("POST", "/seller/service-types/s_cut", "aOn", bad); code != 400 {
			t.Fatalf("bad %v: %d", bad, code)
		}
	}
	var n int64
	db.Raw(`SELECT COUNT(*) FROM shop_departments`).Scan(&n)
	if n != 0 || len(adm.enabled) != 0 {
		t.Fatalf("refused requests must write nothing: links=%d calls=%d", n, len(adm.enabled))
	}

	// A good add uses sensible defaults and links the shop.
	code, out = do("POST", "/seller/service-types/s_cut", "aOn", map[string]any{"price_minor": 25000})
	if code != 200 {
		t.Fatalf("add: %d %v", code, out)
	}
	got := adm.enabled[0]
	if got.ShopID != "shopOn" || got.SubCategoryID != "s_cut" || got.Name != "Haircut" || got.MenuDurationMin != 30 ||
		got.PriceMinor != 25000 || got.Location != domain.LocationInShop || !got.Active || string(got.Mode) != "SLOT" {
		t.Fatalf("defaults: %+v", got)
	}
	db.Raw(`SELECT COUNT(*) FROM shop_departments WHERE shop_id='shopOn'`).Scan(&n)
	if n != 1 {
		t.Fatalf("expected one link, got %d", n)
	}
	// Repeating it is harmless, and the list now shows it as added.
	if code, _ = do("POST", "/seller/service-types/s_cut", "aOn", map[string]any{"price_minor": 30000}); code != 200 {
		t.Fatalf("repeat: %d", code)
	}
	db.Raw(`SELECT COUNT(*) FROM shop_departments WHERE shop_id='shopOn'`).Scan(&n)
	if n != 1 {
		t.Fatalf("repeat must not add a second link, got %d", n)
	}
	_, out = do("GET", "/seller/service-types", "aOn", nil)
	first := out["data"].(map[string]any)["types"].([]any)[0].(map[string]any)
	if first["added"] != true || first["enabled"] != true {
		t.Fatalf("added flags: %v", first)
	}

	// Admin: mark and unmark.
	if code, _ := do("PUT", "/admin/service-types/s_shirt", "", map[string]any{"kind": "bogus"}); code != 400 {
		t.Fatalf("bad kind: %d", code)
	}
	if code, _ := do("PUT", "/admin/service-types/nope", "", map[string]any{"kind": "service"}); code != 404 {
		t.Fatalf("unknown id: %d", code)
	}
	if code, _ := do("PUT", "/admin/service-types/s_shirt", "", map[string]any{"kind": "service"}); code != 200 {
		t.Fatalf("mark: %d", code)
	}
	_, out = do("GET", "/admin/service-types?kind=service", "", nil)
	if len(out["data"].([]any)) != 2 {
		t.Fatalf("admin list: %v", out)
	}

	// The public list is cached per shop, a seller save clears it, and a shop
	// with no services is never cached.
	adm.lists.Store(0)
	pub := NewBookingPublicHandler(nil, nil, adm, "s", nil, nil, nil)
	r2 := gin.New()
	r2.GET("/shops/:shop_id/services", pub.ListShopServices)
	hit := func(shop string) int {
		w := httptest.NewRecorder()
		r2.ServeHTTP(w, httptest.NewRequest("GET", "/shops/"+shop+"/services", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("public list %s: %d", shop, w.Code)
		}
		return int(adm.lists.Load())
	}
	invalidateShopServices("shopOn")
	if hit("shopOn") != 1 || hit("shopOn") != 1 || hit("shopOn") != 1 {
		t.Fatal("repeat visits to a shop with services must come from the cache")
	}
	invalidateShopServices("shopOn")
	if hit("shopOn") != 2 {
		t.Fatal("after a save the next visit must read fresh")
	}
	before := int(adm.lists.Load())
	if hit("ghost") != before+1 || hit("ghost") != before+2 {
		t.Fatal("a shop with no services must not be cached")
	}
}
