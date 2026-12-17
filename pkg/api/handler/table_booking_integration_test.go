//go:build integration

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/service/tablebooking"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fakeAdmin struct {
	interfaces.BookingAdminUseCase
	shop string
}

func (f fakeAdmin) ShopIDForAdmin(ctx context.Context, adminID string) (string, error) {
	return f.shop, nil
}

func tbRouter(t *testing.T) (*gin.Engine, *gorm.DB, string, int64) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	down, _ := os.ReadFile("../../db/migrations/000075_table_booking.down.sql")
	up, _ := os.ReadFile("../../db/migrations/000075_table_booking.up.sql")
	down81, _ := os.ReadFile("../../db/migrations/000081_table_slot_meal.down.sql")
	up81, _ := os.ReadFile("../../db/migrations/000081_table_slot_meal.up.sql")
	down79, _ := os.ReadFile("../../db/migrations/000079_table_booking_bill.down.sql")
	up79, _ := os.ReadFile("../../db/migrations/000079_table_booking_bill.up.sql")
	down84, _ := os.ReadFile("../../db/migrations/000084_table_booking_auto_mode.down.sql")
	up84, _ := os.ReadFile("../../db/migrations/000084_table_booking_auto_mode.up.sql")
	down83, _ := os.ReadFile("../../db/migrations/000083_table_booking_accepting.down.sql")
	up83, _ := os.ReadFile("../../db/migrations/000083_table_booking_accepting.up.sql")
	down78, _ := os.ReadFile("../../db/migrations/000078_table_booking_walkin_reserve.down.sql")
	up78, _ := os.ReadFile("../../db/migrations/000078_table_booking_walkin_reserve.up.sql")
	down77, _ := os.ReadFile("../../db/migrations/000077_table_booking_reviews.down.sql")
	up77, _ := os.ReadFile("../../db/migrations/000077_table_booking_reviews.up.sql")
	db.Exec(`CREATE TABLE IF NOT EXISTS shop_details (id varchar(32) primary key, shop_name text, city text)`)
	db.Exec(string(down84))
	db.Exec(string(down83))
	db.Exec(string(down81))
	db.Exec(string(down79))
	db.Exec(string(down78))
	db.Exec(string(down77))
	db.Exec(string(down))
	for _, m := range [][]byte{up, up77, up78, up79, up81, up83, up84} {
		if err := db.Exec(string(m)).Error; err != nil {
			t.Fatal(err)
		}
	}
	svc := tablebooking.New(db)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	svc.SetClock(func() time.Time { return now })
	shop := fmt.Sprintf("hshop-%d", time.Now().UnixNano())
	var slot int64
	db.Raw(`INSERT INTO table_slot_inventory (shop_id, slot_date, slot_time, capacity) VALUES (?, '2026-12-17','20:00', 4) RETURNING id`, shop).Scan(&slot)

	h := NewTableBookingHandler(svc, fakeAdmin{shop: shop})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	as := func(id string) gin.HandlerFunc { return func(c *gin.Context) { c.Set("userId", id) } }
	r.GET("/avail/:shop_id", h.Availability)
	r.GET("/config/:shop_id", h.Config)
	r.POST("/book", as("cust1"), h.Create)
	r.POST("/book2", as("cust2"), h.Create)
	r.GET("/mine", as("cust1"), h.MyBookings)
	r.POST("/cancel/:id", as("cust1"), h.Cancel)
	r.GET("/seller/bookings", as("owner"), h.SellerBookings)
	r.POST("/seller/b/:id/:action", as("owner"), h.SellerAction)
	r.POST("/review/:id", as("cust1"), h.CreateReview)
	r.POST("/review-other/:id", as("cust2"), h.CreateReview)
	r.GET("/reviews/:shop_id", h.ShopReviews)
	r.POST("/seller/reply/:id", as("owner"), h.SellerReplyReview)
	r.PUT("/seller/templates", as("owner"), h.SellerPutTemplates)
	r.GET("/seller/settings", as("owner"), h.SellerGetSettings)
	r.PUT("/seller/settings", as("owner"), h.SellerPutSettings)
	return r, db, shop, slot
}

func call(r *gin.Engine, method, path string, body any, hdr map[string]string) (int, map[string]any) {
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestTableBookingHTTP_Flow(t *testing.T) {
	r, db, shop, slot := tbRouter(t)
	ctx := context.Background()
	// Not enabled by the admin yet.
	if code, _ := call(r, "POST", "/book", map[string]any{"shop_id": shop, "slot_id": slot, "party_size": 2, "name": "A", "phone": "9876543210"}, nil); code != 404 {
		t.Fatalf("disabled shop booked: %d", code)
	}
	svc := tablebooking.New(db)
	svc.SetAllowed(ctx, shop, true, "admin")

	body := map[string]any{"shop_id": shop, "slot_id": slot, "party_size": 2, "name": "Asha", "phone": "98765 43210"}
	hdr := map[string]string{"Idempotency-Key": "http-key-" + shop}
	code, res := call(r, "POST", "/book", body, hdr)
	if code != 201 {
		t.Fatalf("create = %d %v", code, res)
	}
	data := res["data"].(map[string]any)
	if data["status"] != "CONFIRMED" || data["customer_phone"] != "+919876543210" {
		t.Fatalf("booking %v", data)
	}
	// Retry with the same key: 200 and the same booking.
	code, res2 := call(r, "POST", "/book", body, hdr)
	if code != 200 || res2["data"].(map[string]any)["id"] != data["id"] {
		t.Fatalf("replay = %d %v", code, res2)
	}
	// Validation: bad phone, no key.
	if code, res := call(r, "POST", "/book", map[string]any{"shop_id": shop, "slot_id": slot, "party_size": 2, "name": "A", "phone": "123"}, hdr); code != 400 ||
		res["error"].(map[string]any)["code"] != "INVALID_INPUT" {
		t.Fatalf("bad phone = %d %v", code, res)
	}
	if code, _ := call(r, "POST", "/book", body, nil); code != 400 {
		t.Fatalf("missing idempotency key = %d", code)
	}
	// Slot full: capacity 4, 2 taken; another party of 3 gets 409 SLOT_FULL.
	code, full := call(r, "POST", "/book2", map[string]any{"shop_id": shop, "slot_id": slot, "party_size": 3, "name": "B", "phone": "9812345678"}, map[string]string{"Idempotency-Key": "k2-" + shop})
	errObj, _ := full["error"].(map[string]any)
	if code != 409 || errObj["code"] != "SLOT_FULL" || errObj["details"] == nil {
		t.Fatalf("full = %d %v", code, full)
	}
	// My bookings.
	if code, mine := call(r, "GET", "/mine", nil, nil); code != 200 || len(mine["data"].(map[string]any)["bookings"].([]any)) != 1 {
		t.Fatalf("mine = %d %v", code, mine)
	}
	// Seller: Today screen, then Arrived → Seated → Completed.
	code, today := call(r, "GET", "/seller/bookings?date=2026-12-17", nil, nil)
	list := today["data"].(map[string]any)["bookings"].([]any)
	if code != 200 || len(list) != 1 {
		t.Fatalf("today = %d %v", code, today)
	}
	id := fmt.Sprint(int64(list[0].(map[string]any)["id"].(float64)))
	for _, a := range []string{"arrived", "seated", "bill", "completed"} {
		var body any
		if a == "bill" {
			if code, res := call(r, "POST", "/seller/b/"+id+"/bill", map[string]any{"amount": 0}, nil); code != 400 {
				t.Fatalf("zero bill = %d %v", code, res)
			}
			body = map[string]any{"amount": 1250.5}
		}
		code, res := call(r, "POST", "/seller/b/"+id+"/"+a, body, nil)
		if code != 200 {
			t.Fatalf("%s = %d %v", a, code, res)
		}
		if a == "bill" && res["data"].(map[string]any)["bill_amount_minor"].(float64) != 125050 {
			t.Fatalf("bill stored as %v", res["data"])
		}
	}
	if _, td := call(r, "GET", "/seller/bookings?date=2026-12-17", nil, nil); td["data"].(map[string]any)["billed_minor"].(float64) != 125050 {
		t.Fatalf("day total = %v", td["data"])
	}
	// A finished booking cannot be cancelled: 409 INVALID_TRANSITION.
	code, bad := call(r, "POST", "/seller/b/"+id+"/cancel", nil, nil)
	if code != 409 || bad["error"].(map[string]any)["code"] != "INVALID_TRANSITION" {
		t.Fatalf("cancel completed = %d %v", code, bad)
	}
	if code, _ := call(r, "POST", "/seller/b/"+id+"/explode", nil, nil); code != 400 {
		t.Fatalf("unknown action = %d", code)
	}
	// Customer cancel of a stranger's booking is a 404, not a leak.
	if code, _ := call(r, "POST", "/cancel/999999", nil, nil); code != 404 {
		t.Fatalf("cancel unknown = %d", code)
	}

	// Reviews: the guest reviews the finished visit; others cannot; the shop replies.
	if code, res := call(r, "POST", "/review-other/"+id, map[string]any{"rating": 5}, nil); code != 404 {
		t.Fatalf("stranger review = %d %v", code, res)
	}
	if code, res := call(r, "POST", "/review/"+id, map[string]any{"rating": 9}, nil); code != 400 {
		t.Fatalf("bad rating = %d %v", code, res)
	}
	code, rv := call(r, "POST", "/review/"+id, map[string]any{"rating": 5, "comment": "Wonderful evening"}, nil)
	if code != 200 {
		t.Fatalf("review = %d %v", code, rv)
	}
	if code, res := call(r, "POST", "/review/"+id, map[string]any{"rating": 3}, nil); code != 409 {
		t.Fatalf("second review = %d %v", code, res)
	}
	code, pub := call(r, "GET", "/reviews/"+shop, nil, nil)
	pd := pub["data"].(map[string]any)
	if code != 200 || pd["summary"].(map[string]any)["count"].(float64) != 1 || len(pd["reviews"].([]any)) != 1 {
		t.Fatalf("public reviews = %d %v", code, pub)
	}
	rid := fmt.Sprint(int64(rv["data"].(map[string]any)["id"].(float64)))
	if code, res := call(r, "POST", "/seller/reply/"+rid, map[string]any{"reply": "Thank you, Asha!"}, nil); code != 200 {
		t.Fatalf("reply = %d %v", code, res)
	}
}

// The seller app's Booking mode section: every value it can send is saved,
// read back, and bad values are refused with a message.
func TestTableBookingHTTP_BookingMode(t *testing.T) {
	r, db, shop, _ := tbRouter(t)
	tablebooking.New(db).SetAllowed(context.Background(), shop, true, "admin")
	put := func(mode string, grace, reserve int) (int, map[string]any) {
		return call(r, "PUT", "/seller/settings", map[string]any{
			"booking_mode": mode, "grace_minutes": grace, "walk_in_reserve_pct": reserve, "timezone": "Asia/Kolkata",
		}, nil)
	}
	for _, mode := range []string{"manual", "instant", "auto"} {
		for _, grace := range []int{10, 15, 20} {
			for _, reserve := range []int{0, 10, 20, 30} {
				if code, res := put(mode, grace, reserve); code != 200 {
					t.Fatalf("put %s/%d/%d = %d %v", mode, grace, reserve, code, res)
				}
				_, got := call(r, "GET", "/seller/settings", nil, nil)
				d := got["data"].(map[string]any)
				if d["booking_mode"] != mode || int(d["grace_minutes"].(float64)) != grace ||
					int(d["walk_in_reserve_pct"].(float64)) != reserve {
					t.Fatalf("read back %v after %s/%d/%d", d, mode, grace, reserve)
				}
			}
		}
	}
	for _, bad := range []struct {
		mode           string
		grace, reserve int
	}{{"turbo", 15, 0}, {"instant", 2, 0}, {"instant", 45, 0}, {"instant", 15, 90}} {
		if code, res := put(bad.mode, bad.grace, bad.reserve); code != 400 {
			t.Fatalf("bad %+v = %d %v", bad, code, res)
		}
	}
}

// The restaurant-status switch: pausing stops new online bookings at once,
// an older app that omits the field never flips it, and resuming reopens.
func TestTableBookingHTTP_PauseRestaurant(t *testing.T) {
	r, db, shop, slot := tbRouter(t)
	tablebooking.New(db).SetAllowed(context.Background(), shop, true, "admin")
	base := map[string]any{"booking_mode": "instant", "grace_minutes": 15, "walk_in_reserve_pct": 0, "timezone": "Asia/Kolkata"}
	with := func(accepting any) map[string]any {
		m := map[string]any{}
		for k, v := range base {
			m[k] = v
		}
		if accepting != nil {
			m["accepting_bookings"] = accepting
		}
		return m
	}
	enabled := func() bool {
		_, res := call(r, "GET", "/config/"+shop, nil, nil)
		return res["data"].(map[string]any)["enabled"] == true
	}
	book := func(key string) int {
		code, res := call(r, "POST", "/book", map[string]any{"shop_id": shop, "slot_id": slot, "party_size": 2, "name": "Asha", "phone": "9876543210"}, map[string]string{"Idempotency-Key": key + shop})
		if code != 201 && res["error"].(map[string]any)["code"] != "NOT_AVAILABLE" {
			t.Fatalf("unexpected refusal %v", res)
		}
		return code
	}
	if !enabled() {
		t.Fatal("a restaurant that never touched the switch must be open")
	}
	if code, res := call(r, "PUT", "/seller/settings", with(false), nil); code != 200 || res["data"].(map[string]any)["accepting_bookings"] != false {
		t.Fatalf("pause = %d %v", code, res)
	}
	if enabled() {
		t.Fatal("paused restaurant still shows as bookable")
	}
	if code, _ := call(r, "GET", "/avail/"+shop+"?date=2026-12-17&party=2", nil, nil); code != 404 {
		t.Fatalf("availability while paused = %d", code)
	}
	if code := book("paused-"); code != 400 {
		t.Fatalf("booking while paused = %d", code)
	}
	// Changing another setting without the field leaves it paused.
	if code, _ := call(r, "PUT", "/seller/settings", with(nil), nil); code != 200 {
		t.Fatal("put without the field failed")
	}
	if enabled() {
		t.Fatal("an update without the field reopened the restaurant")
	}
	if code, _ := call(r, "PUT", "/seller/settings", with(true), nil); code != 200 || !enabled() {
		t.Fatal("resume did not reopen")
	}
	if code := book("open-"); code != 201 {
		t.Fatalf("booking after resume = %d", code)
	}
}
