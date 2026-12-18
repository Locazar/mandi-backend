//go:build integration

package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/service/tablebooking"
	"github.com/rohit221990/mandi-backend/pkg/service/walkincheckin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestWalkInStaffBoard(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	mig := func(n string) string { b, _ := os.ReadFile("../../db/migrations/" + n); return string(b) }
	db.Exec(`CREATE TABLE IF NOT EXISTS shop_details (id varchar(32) primary key, shop_name text, city text)`)
	for _, n := range []string{"000086_walkin_staff.down.sql", "000085_walkin_checkins.down.sql", "000084_table_booking_auto_mode.down.sql",
		"000083_table_booking_accepting.down.sql", "000081_table_slot_meal.down.sql", "000079_table_booking_bill.down.sql",
		"000078_table_booking_walkin_reserve.down.sql", "000077_table_booking_reviews.down.sql", "000075_table_booking.down.sql"} {
		db.Exec(mig(n))
	}
	for _, n := range []string{"000075_table_booking.up.sql", "000077_table_booking_reviews.up.sql", "000078_table_booking_walkin_reserve.up.sql",
		"000079_table_booking_bill.up.sql", "000081_table_slot_meal.up.sql", "000083_table_booking_accepting.up.sql",
		"000084_table_booking_auto_mode.up.sql", "000085_walkin_checkins.up.sql", "000086_walkin_staff.up.sql"} {
		if err := db.Exec(mig(n)).Error; err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
	shop := fmt.Sprintf("sshop-%d", time.Now().UnixNano())
	other := shop + "-o"
	db.Exec(`INSERT INTO shop_details (id, shop_name, city) VALUES (?, 'Spice Garden', 'Jaipur'), (?, 'Other', 'Jaipur')`, shop, other)
	var slot, otherSlot int64
	// 20:00 IST on 17 Dec; the clock below is 20:10 IST.
	db.Raw(`INSERT INTO table_slot_inventory (shop_id, slot_date, slot_time, capacity) VALUES (?, '2026-12-17','20:00', 4) RETURNING id`, shop).Scan(&slot)
	db.Raw(`INSERT INTO table_slot_inventory (shop_id, slot_date, slot_time, capacity) VALUES (?, '2026-12-17','20:00', 4) RETURNING id`, other).Scan(&otherSlot)
	db.Exec(`INSERT INTO table_booking_shop_access (shop_id, allowed, updated_by, updated_at) VALUES (?, true, 't', NOW()), (?, true, 't', NOW())`, shop, other)

	now := time.Date(2026, 12, 17, 14, 40, 0, 0, time.UTC)
	clock := &now
	tsvc := tablebooking.New(db)
	tsvc.SetClock(func() time.Time { return *clock })
	wsvc := walkincheckin.New(db)
	wsvc.SetClock(func() time.Time { return *clock })
	adm := fakeAdmin{shop: shop}
	pub := NewWalkInCheckinHandler(wsvc, adm)
	st := NewWalkInStaffHandler(wsvc, tsvc, adm)
	st.boards = newShortCache(0) // see fresh data on every call

	gin.SetMode(gin.TestMode)
	r := gin.New()
	as := func(c *gin.Context) { c.Set("userId", "admin1") }
	r.POST("/pub/:shop_id", pub.Submit)
	r.GET("/mgr", as, st.Status)
	r.POST("/mgr", as, st.CreateLink)
	r.DELETE("/mgr", as, st.RevokeLink)
	r.GET("/s/:token/board", st.Board)
	r.POST("/s/:token/walk-ins/:id/seat", st.Seat)
	r.POST("/s/:token/bookings/:id/:action", st.BookingAction)

	do := func(method, path, pin string, body any) (*httptest.ResponseRecorder, map[string]any) {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if pin != "" {
			req.Header.Set("Authorization", "Pin "+pin)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w, out
	}
	errCode := func(m map[string]any) string {
		e, _ := m["error"].(map[string]any)
		c, _ := e["code"].(string)
		return c
	}

	// Manager: bad settings are refused; a good link carries a token.
	if w, _ := do("POST", "/mgr", "", map[string]any{"hours": 0}); w.Code != http.StatusBadRequest {
		t.Fatalf("zero hours: %d", w.Code)
	}
	if w, _ := do("POST", "/mgr", "", map[string]any{"hours": 24, "pin": "12"}); w.Code != http.StatusBadRequest {
		t.Fatalf("short pin: %d", w.Code)
	}
	w, out := do("POST", "/mgr", "", map[string]any{"hours": 24, "pin": "1234"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create link: %d %s", w.Code, w.Body.String())
	}
	token := out["data"].(map[string]any)["token"].(string)
	if len(token) != 48 {
		t.Fatalf("token %q", token)
	}

	// PIN gate.
	board := "/s/" + token + "/board"
	if w, o := do("GET", board, "", nil); w.Code != http.StatusUnauthorized || errCode(o) != "PIN_REQUIRED" {
		t.Fatalf("no pin: %d %v", w.Code, o)
	}
	if w, o := do("GET", board, "9999", nil); w.Code != http.StatusUnauthorized || errCode(o) != "PIN_WRONG" {
		t.Fatalf("wrong pin: %d %v", w.Code, o)
	}
	if w, o := do("GET", "/s/"+token[:40]+"/board", "1234", nil); w.Code != http.StatusNotFound {
		t.Fatalf("bad token: %d %v", w.Code, o)
	}
	if w, _ := do("GET", board, "1234", nil); w.Code != http.StatusOK {
		t.Fatalf("good pin: %d", w.Code)
	}

	// A guest scans the QR with a party size; staff see them.
	do("POST", "/pub/"+shop, "", map[string]any{"phone": "9876543210", "name": "Asha", "party_size": 3})
	do("POST", "/pub/"+shop, "", map[string]any{"phone": "9123456780", "name": "Big group", "party_size": 5})
	_, out = do("GET", board, "1234", nil)
	data := out["data"].(map[string]any)
	walkins := data["walkins"].([]any)
	if len(walkins) != 2 || data["shop_name"] != "Spice Garden" {
		t.Fatalf("board: %v", data)
	}
	asha := int64(walkins[0].(map[string]any)["id"].(float64))
	group := int64(walkins[1].(map[string]any)["id"].(float64))

	// Seating needs the staff member's name.
	seat := func(id int64, body map[string]any) (*httptest.ResponseRecorder, map[string]any) {
		return do("POST", fmt.Sprintf("/s/%s/walk-ins/%d/seat", token, id), "1234", body)
	}
	if w, _ := seat(asha, map[string]any{}); w.Code != http.StatusBadRequest {
		t.Fatalf("seat without a name: %d", w.Code)
	}

	// Two staff race for the same guest: exactly one wins.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, name := range []string{"Ravi", "Meena"} {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			codes[i], _ = func() (int, any) { w, _ := seat(asha, map[string]any{"staff_name": name}); return w.Code, nil }()
		}(i, name)
	}
	wg.Wait()
	if !(codes[0] == 200 && codes[1] == 409) && !(codes[0] == 409 && codes[1] == 200) {
		t.Fatalf("race outcomes %v", codes)
	}
	var seated struct {
		Status string
		Party  int
	}
	db.Raw(`SELECT status, party_size AS party FROM table_bookings WHERE shop_id = ? ORDER BY id DESC LIMIT 1`, shop).Scan(&seated)
	if seated.Status != "SEATED" || seated.Party != 3 {
		t.Fatalf("seated booking: %+v", seated)
	}
	var n int
	db.Raw(`SELECT COUNT(*) FROM table_bookings WHERE shop_id = ?`, shop).Scan(&n)
	if n != 1 {
		t.Fatalf("exactly one booking, got %d", n)
	}
	// The same guest again: already handled, by someone.
	if w, o := seat(asha, map[string]any{"staff_name": "Ravi"}); w.Code != http.StatusConflict || errCode(o) != "ALREADY_HANDLED" {
		t.Fatalf("seat twice: %d %v", w.Code, o)
	}

	// 3 of 4 seats are used: a party of 5 cannot be seated and goes back to waiting.
	if w, o := seat(group, map[string]any{"staff_name": "Ravi"}); w.Code != http.StatusConflict || errCode(o) != "SLOT_FULL" {
		t.Fatalf("too big: %d %v", w.Code, o)
	}
	var gs string
	db.Raw(`SELECT status FROM walkin_checkins WHERE id = ?`, group).Scan(&gs)
	if gs != "waiting" {
		t.Fatalf("a guest that could not be seated must stay waiting, got %q", gs)
	}

	// Staff can complete a booking, but not cancel or no-show it.
	var bid int64
	db.Raw(`SELECT id FROM table_bookings WHERE shop_id = ?`, shop).Scan(&bid)
	act := func(a string) int {
		w, _ := do("POST", fmt.Sprintf("/s/%s/bookings/%d/%s", token, bid, a), "1234", map[string]any{"staff_name": "Ravi"})
		return w.Code
	}
	if c := act("cancel"); c != http.StatusBadRequest {
		t.Fatalf("cancel is the manager's: %d", c)
	}
	if c := act("no_show"); c != http.StatusBadRequest {
		t.Fatalf("no_show is the manager's: %d", c)
	}
	if c := act("completed"); c != http.StatusOK {
		t.Fatalf("complete: %d", c)
	}

	// The activity is recorded for the manager.
	_, out = do("GET", "/mgr", "", nil)
	if lg := out["data"].(map[string]any)["log"].([]any); len(lg) < 2 {
		t.Fatalf("log: %v", lg)
	}

	// A link for another restaurant cannot touch this one's booking.
	otherLink, err := wsvc.CreateLink(t.Context(), other, "x", time.Hour, "")
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := do("POST", fmt.Sprintf("/s/%s/bookings/%d/arrived", otherLink.Token, bid), "", map[string]any{"staff_name": "Eve"}); w.Code == http.StatusOK {
		t.Fatalf("another shop's link must not change this booking")
	}

	// Lock-out after repeated wrong PINs, even for the right PIN.
	for i := 0; i < walkincheckin.MaxPinFailures; i++ {
		do("GET", board, "0000", nil)
	}
	if w, o := do("GET", board, "1234", nil); w.Code != http.StatusTooManyRequests || errCode(o) != "LOCKED" {
		t.Fatalf("locked: %d %v", w.Code, o)
	}
	later := now.Add(walkincheckin.LockFor + time.Minute)
	clock = &later
	if w, _ := do("GET", board, "1234", nil); w.Code != http.StatusOK {
		t.Fatalf("lock should lift: %d", w.Code)
	}

	// Expiry and switching off.
	past := now.Add(48 * time.Hour)
	clock = &past
	if w, o := do("GET", board, "1234", nil); w.Code != http.StatusGone || errCode(o) != "LINK_EXPIRED" {
		t.Fatalf("expired: %d %v", w.Code, o)
	}
	clock = &now
	w, out = do("POST", "/mgr", "", map[string]any{"hours": 2})
	newToken := out["data"].(map[string]any)["token"].(string)
	if w.Code != http.StatusCreated {
		t.Fatalf("new link: %d", w.Code)
	}
	if w, _ := do("GET", board, "1234", nil); w.Code != http.StatusNotFound { // the old link is replaced
		t.Fatalf("replaced link must stop working: %d", w.Code)
	}
	do("DELETE", "/mgr", "", nil)
	if w, _ := do("GET", "/s/"+newToken+"/board", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("revoked link: %d", w.Code)
	}
}

func TestWalkInPurge(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	mig := func(n string) string { b, _ := os.ReadFile("../../db/migrations/" + n); return string(b) }
	db.Exec(mig("000086_walkin_staff.down.sql"))
	db.Exec(mig("000085_walkin_checkins.down.sql"))
	for _, n := range []string{"000085_walkin_checkins.up.sql", "000086_walkin_staff.up.sql"} {
		if err := db.Exec(mig(n)).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Exec(`INSERT INTO walkin_checkins (shop_id, phone, status, created_at) VALUES
		('p', '+919000000001', 'attended', NOW() - INTERVAL '100 days'),
		('p', '+919000000002', 'waiting',  NOW() - INTERVAL '100 days'),
		('p', '+919000000003', 'attended', NOW() - INTERVAL '1 day')`)
	db.Exec(`INSERT INTO walkin_staff_log (shop_id, action, created_at) VALUES ('p','seat', NOW() - INTERVAL '100 days'), ('p','seat', NOW())`)
	db.Exec(`INSERT INTO walkin_staff_links (shop_id, token, expires_at, created_at) VALUES
		('p', 'old-expired', NOW() - INTERVAL '40 days', NOW() - INTERVAL '50 days'),
		('p', 'still-valid', NOW() + INTERVAL '1 day', NOW())`)
	n, err := walkincheckin.New(db).Purge(t.Context())
	if err != nil || n != 3 {
		t.Fatalf("purged %d rows, err %v", n, err)
	}
	var left int
	db.Raw(`SELECT COUNT(*) FROM walkin_checkins`).Scan(&left)
	if left != 2 { // an old guest still waiting is kept; so is the recent one
		t.Fatalf("check-ins left: %d", left)
	}
	db.Raw(`SELECT COUNT(*) FROM walkin_staff_links`).Scan(&left)
	if left != 1 {
		t.Fatalf("links left: %d", left)
	}
}
