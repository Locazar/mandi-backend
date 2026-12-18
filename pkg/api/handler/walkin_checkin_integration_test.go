//go:build integration

package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/service/walkincheckin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestWalkInCheckinHTTP(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	down, _ := os.ReadFile("../../db/migrations/000085_walkin_checkins.down.sql")
	up, _ := os.ReadFile("../../db/migrations/000085_walkin_checkins.up.sql")
	down86, _ := os.ReadFile("../../db/migrations/000086_walkin_staff.down.sql")
	up86, _ := os.ReadFile("../../db/migrations/000086_walkin_staff.up.sql")
	db.Exec(`CREATE TABLE IF NOT EXISTS shop_details (id varchar(32) primary key, shop_name text, city text)`)
	db.Exec(string(down86))
	db.Exec(string(down))
	for _, m := range [][]byte{up, up86} {
		if err := db.Exec(string(m)).Error; err != nil {
			t.Fatal(err)
		}
	}
	shop := fmt.Sprintf("wshop-%d", time.Now().UnixNano())
	other := shop + "-other"
	db.Exec(`INSERT INTO shop_details (id, shop_name) VALUES (?, 'Glow Salon'), (?, 'Other')`, shop, other)

	svc := walkincheckin.New(db)
	h := NewWalkInCheckinHandler(svc, fakeAdmin{shop: shop})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	as := func(c *gin.Context) { c.Set("userId", "admin1") }
	r.POST("/pub/:shop_id", h.Submit)
	r.GET("/sel", as, h.SellerList)
	r.GET("/link", as, h.SellerLink)
	r.POST("/sel/:id/:action", as, h.SellerAction)

	do := func(method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rd)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w, out
	}

	// The QR opens the shop's name-based address, never its id.
	if _, out := do("GET", "/link", nil); out["data"].(map[string]any)["url"] != "https://locazar.in/shop/glow-salon/walk-in" {
		t.Fatalf("link: %v", out)
	}

	// One network cannot flood a shop's list.
	h.perNet = newWindowLimiter(2, time.Minute)
	for i, want := range []int{http.StatusCreated, http.StatusCreated, http.StatusTooManyRequests} {
		if w, _ := do("POST", "/pub/"+other, map[string]string{"phone": fmt.Sprintf("981234567%d", i)}); w.Code != want {
			t.Fatalf("limit %d: got %d want %d", i, w.Code, want)
		}
	}
	h.perNet = newWindowLimiter(1000, time.Minute)

	// Only the phone is required.
	if w, _ := do("POST", "/pub/"+shop, map[string]string{"name": "Asha"}); w.Code != http.StatusBadRequest {
		t.Fatalf("missing phone: %d", w.Code)
	}
	if w, _ := do("POST", "/pub/"+shop, map[string]string{"phone": "12345"}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad phone: %d", w.Code)
	}
	if w, _ := do("POST", "/pub/nope-shop", map[string]string{"phone": "9876543210"}); w.Code != http.StatusNotFound {
		t.Fatalf("unknown shop: %d", w.Code)
	}
	if w, _ := do("POST", "/pub/"+shop, map[string]string{"phone": "9876543210"}); w.Code != http.StatusCreated {
		t.Fatalf("phone only: %d %s", w.Code, w.Body.String())
	}
	// Same person again: same entry, updated; no duplicate.
	if w, _ := do("POST", "/pub/"+shop, map[string]string{"phone": "+91 98765 43210", "name": "Asha", "query": "Hair spa", "occasion": "Birthday"}); w.Code != http.StatusCreated {
		t.Fatalf("again: %d", w.Code)
	}
	do("POST", "/pub/"+shop, map[string]string{"phone": "9123456780", "name": "Ravi"})
	// Another shop's list stays separate.
	db.Exec(`INSERT INTO walkin_checkins (shop_id, phone) VALUES (?, '+919000000001')`, other)

	_, out := do("GET", "/sel", nil)
	data := out["data"].(map[string]any)
	items := data["items"].([]any)
	if len(items) != 2 || data["waiting"].(float64) != 2 {
		t.Fatalf("want 2 waiting, got %v", data)
	}
	first := items[0].(map[string]any)
	if first["phone"] != "+919876543210" || first["name"] != "Asha" || first["query"] != "Hair spa" || first["occasion"] != "Birthday" {
		t.Fatalf("first entry %v", first)
	}

	id := fmt.Sprintf("%d", int64(first["id"].(float64)))
	if w, _ := do("POST", "/sel/"+id+"/attend", nil); w.Code != http.StatusOK {
		t.Fatalf("attend: %d", w.Code)
	}
	if w, _ := do("POST", "/sel/"+id+"/attend", nil); w.Code != http.StatusOK { // repeat is harmless
		t.Fatalf("attend twice: %d", w.Code)
	}
	if w, _ := do("POST", "/sel/"+id+"/explode", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("bad action: %d", w.Code)
	}
	var otherID int64
	db.Raw(`SELECT id FROM walkin_checkins WHERE shop_id = ?`, other).Scan(&otherID)
	if w, _ := do("POST", fmt.Sprintf("/sel/%d/attend", otherID), nil); w.Code != http.StatusNotFound {
		t.Fatalf("another shop's entry must be untouchable: %d", w.Code)
	}
	_, out = do("GET", "/sel", nil)
	if n := len(out["data"].(map[string]any)["items"].([]any)); n != 1 {
		t.Fatalf("1 waiting after attend, got %d", n)
	}
	_, out = do("GET", "/sel?status=done", nil)
	if n := len(out["data"].(map[string]any)["items"].([]any)); n != 1 {
		t.Fatalf("1 done, got %d", n)
	}
	if w, _ := do("GET", "/sel?status=zzz", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("bad status: %d", w.Code)
	}
	do("POST", "/sel/"+id+"/reopen", nil)
	_, out = do("GET", "/sel", nil)
	if n := len(out["data"].(map[string]any)["items"].([]any)); n != 2 {
		t.Fatalf("reopen should list 2, got %d", n)
	}
}
