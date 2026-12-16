//go:build integration

package usecase_test

// 1000 people at once, against a real Postgres, through the real use case and
// repositories (the same code the API runs), with the production connection
// pool size (20). Run:
//
//   DATABASE_URL="host=localhost user=postgres dbname=mandi_test port=54331 sslmode=disable" \
//     go test -tags integration ./pkg/usecase -run TestLoad -v -timeout 10m

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/repository"
	"github.com/rohit221990/mandi-backend/pkg/usecase"
	ucinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var istZone = time.FixedZone("IST", 5*3600+1800)

type loadShop struct {
	db       *gorm.DB
	uc       ucinterfaces.BookingUseCase
	staff    []string
	tomorrow time.Time // UTC midnight of the shop-local day being booked
}

func loadSetup(t *testing.T, staffCount int) *loadShop {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	// Exactly what pkg/db/connection.go configures in production.
	sqlDB.SetMaxOpenConns(20)
	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetConnMaxLifetime(30 * time.Minute)

	exec := func(q string) {
		if err := db.Exec(q).Error; err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`DROP SCHEMA public CASCADE`)
	exec(`CREATE SCHEMA public`)
	exec(`CREATE TABLE admins (id varchar(32) primary key, status varchar(50))`)
	exec(`CREATE TABLE shop_details (id varchar(32) primary key, admin_id varchar(32), shop_name varchar(100), city text)`)
	exec(`CREATE TABLE sub_categories (id varchar(32) primary key, category_id varchar(32))`)
	for _, m := range []string{"000064_booking_core", "000065_booking_cancel_reason", "000066_booking_visit_feedback", "000067_booking_blocks",
		"000068_booking_rules_phase1", "000069_booking_rules_phase2", "000070_booking_rules_phase3", "000072_service_slot_step", "000073_booking_shop_access", "000074_booking_appointment_types"} {
		up, err := os.ReadFile("../db/migrations/" + m + ".up.sql")
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(string(up)).Error; err != nil {
			t.Fatalf("migration %s: %v", m, err)
		}
	}
	exec(`INSERT INTO admins (id, status) VALUES ('adm1','active')`)
	exec(`INSERT INTO shop_details (id, admin_id, shop_name) VALUES ('shop_1','adm1','Load Salon')`)
	exec(`INSERT INTO sub_categories (id, category_id) VALUES ('sc1','c1'),('sc2','c1')`)

	cfgRepo := repository.NewBookingConfigRepository(db)
	cfg := usecase.NewBookingConfigUseCase(cfgRepo)
	ctx := context.Background()
	if err := cfg.SyncCatalog(ctx); err != nil {
		t.Fatalf("sync catalog: %v", err)
	}
	if err := cfg.SetOverride(ctx, domain.ConfigLevelShop, "shop_1", map[string]any{
		"booking.enabled": true, "availability.defaultOpen": "09:00", "availability.defaultClose": "21:00",
		"customer.maxActivePerShopPerDay": 2, "customer.maxActivePerShop": 5,
	}, "test"); err != nil {
		t.Fatalf("shop config: %v", err)
	}

	svcRepo := repository.NewBookingServiceRepository(db)
	bkRepo := repository.NewBookingRepository(db)
	svc := &domain.BookingService{ShopID: "shop_1", SubCategoryID: "sc1", Name: "Haircut", Mode: domain.BookingModeSlot,
		MenuDurationMin: 30, PriceDisplayCurrency: "INR", Location: domain.LocationInShop, Active: true}
	if err := svcRepo.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	s := &loadShop{db: db, staff: nil}
	for i := 0; i < staffCount; i++ {
		r := &domain.BookingResource{ShopID: "shop_1", Type: domain.ResourceStaff, Name: fmt.Sprintf("Staff %d", i+1), Capacity: 1, Active: true}
		if err := svcRepo.CreateResource(ctx, r); err != nil {
			t.Fatal(err)
		}
		s.staff = append(s.staff, r.ID)
	}
	s.uc = usecase.NewBookingUseCase(bkRepo, svcRepo, cfg, nil)
	n := time.Now().In(istZone).AddDate(0, 0, 1)
	s.tomorrow = time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
	return s
}

func (s *loadShop) serviceID(t *testing.T) string {
	var id string
	if err := s.db.Raw(`SELECT id FROM booking_services WHERE shop_id='shop_1' LIMIT 1`).Scan(&id).Error; err != nil || id == "" {
		t.Fatalf("service: %v", err)
	}
	return id
}

// at returns hh:mm IST on the booked day, in UTC.
func (s *loadShop) at(h, m int) time.Time {
	return time.Date(s.tomorrow.Year(), s.tomorrow.Month(), s.tomorrow.Day(), h, m, 0, 0, istZone).UTC()
}

type latencies struct {
	mu sync.Mutex
	d  []time.Duration
}

func (l *latencies) add(d time.Duration) { l.mu.Lock(); l.d = append(l.d, d); l.mu.Unlock() }
func (l *latencies) summary() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.d) == 0 {
		return "none"
	}
	sort.Slice(l.d, func(i, j int) bool { return l.d[i] < l.d[j] })
	p := func(q float64) time.Duration { return l.d[int(q*float64(len(l.d)-1))].Round(time.Millisecond) }
	return fmt.Sprintf("p50 %v  p90 %v  p99 %v  max %v", p(0.5), p(0.9), p(0.99), l.d[len(l.d)-1].Round(time.Millisecond))
}

// overlaps counts pairs of live bookings on one staff member that overlap, read
// straight from the database (the exclusion constraint should make this 0).
func (s *loadShop) overlaps(t *testing.T) int {
	var n int
	err := s.db.Raw(`
		SELECT COUNT(*) FROM bookings a JOIN bookings b
		  ON a.resource_id = b.resource_id AND a.id < b.id
		 AND a.start_at < b.end_at AND b.start_at < a.end_at
		WHERE a.status IN ('REQUESTED','CONFIRMED','CHECKED_IN','IN_SERVICE','COMPLETED')
		  AND b.status IN ('REQUESTED','CONFIRMED','CHECKED_IN','IN_SERVICE','COMPLETED')`).Scan(&n).Error
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func classify(err error) string {
	switch {
	case err == nil:
		return "booked"
	case errors.Is(err, usecase.ErrSlotTaken):
		return "slot taken (409)"
	case errors.Is(err, usecase.ErrTooManyActive):
		return "too many active"
	case errors.Is(err, usecase.ErrCustomerOverlap):
		return "customer overlap"
	case errors.Is(err, usecase.ErrOutsideWindow):
		return "outside window"
	default:
		return "OTHER: " + err.Error()
	}
}

// 1000 customers press "Request booking" at the same instant. 600 go for the 8
// popular times, 400 pick from the availability list they all fetched at the
// same moment. 4 staff, so at most 4 can have any one time.
func TestLoad_1000CustomersAtOnce(t *testing.T) {
	s := loadSetup(t, 4)
	svcID := s.serviceID(t)
	ctx := context.Background()
	rng := rand.New(rand.NewSource(11))

	// Everyone loads the day first (1000 availability reads at once).
	var readLat latencies
	var listMu sync.Mutex
	var list []ucinterfaces.AvailabilitySlot
	var wg sync.WaitGroup
	start := make(chan struct{})
	var readErrs int64
	for i := 0; i < 1000; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			t0 := time.Now()
			out, err := s.uc.AvailableSlots(ctx, "shop_1", []string{svcID}, "", s.tomorrow)
			readLat.add(time.Since(t0))
			if err != nil {
				atomic.AddInt64(&readErrs, 1)
				return
			}
			listMu.Lock()
			if list == nil {
				list = out
			}
			listMu.Unlock()
		}()
	}
	t0 := time.Now()
	close(start)
	wg.Wait()
	t.Logf("1000 simultaneous availability reads: %v total | %s | errors %d | %d start times offered", time.Since(t0).Round(time.Millisecond), readLat.summary(), readErrs, len(list))
	if readErrs > 0 || len(list) == 0 {
		t.Fatalf("availability reads failed (%d errors, %d times)", readErrs, len(list))
	}

	hot := []time.Time{s.at(10, 0), s.at(11, 0), s.at(12, 0), s.at(15, 0), s.at(16, 0), s.at(17, 0), s.at(18, 0), s.at(19, 0)}
	var bookLat latencies
	var mu sync.Mutex
	outcome := map[string]int{}
	byStart := map[time.Time]int{}
	var rejected []time.Time // the times people asked for and were told were taken
	start2 := make(chan struct{})
	for i := 0; i < 1000; i++ {
		want := hot[i%len(hot)]
		if i >= 600 {
			want = list[rng.Intn(len(list))].Start
		}
		wg.Add(1)
		go func(i int, want time.Time) {
			defer wg.Done()
			<-start2
			t1 := time.Now()
			b, err := s.uc.CreateBooking(ctx, ucinterfaces.CreateBookingInput{
				ShopID: "shop_1", ServiceIDs: []string{svcID}, Start: want,
				CustomerName: fmt.Sprintf("Cust %04d", i), CustomerPhone: fmt.Sprintf("+9199%08d", i),
				Source: domain.BookingSourceWeb, IdempotencyKey: fmt.Sprintf("k-%d", i),
			})
			bookLat.add(time.Since(t1))
			mu.Lock()
			outcome[classify(err)]++
			if err == nil {
				byStart[*b.StartAt]++
			} else if errors.Is(err, usecase.ErrSlotTaken) {
				rejected = append(rejected, want)
			}
			mu.Unlock()
		}(i, want)
	}
	t0 = time.Now()
	close(start2)
	wg.Wait()
	elapsed := time.Since(t0)

	booked := outcome["booked"]
	t.Logf("1000 simultaneous bookings finished in %v (%.0f requests/s) | %s", elapsed.Round(time.Millisecond), 1000/elapsed.Seconds(), bookLat.summary())
	keys := make([]string, 0, len(outcome))
	for k := range outcome {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("  %-22s %d", k, outcome[k])
	}

	// ── The invariants ──────────────────────────────────────────────────
	if n := s.overlaps(t); n != 0 {
		t.Errorf("DOUBLE BOOKING: %d overlapping bookings on one staff member", n)
	}
	var rows int
	_ = s.db.Raw(`SELECT COUNT(*) FROM bookings WHERE shop_id='shop_1'`).Scan(&rows).Error
	if rows != booked {
		t.Errorf("bookings in the database (%d) != bookings reported as made (%d)", rows, booked)
	}
	for start, n := range byStart {
		if n > len(s.staff) {
			t.Errorf("%d bookings at %s with only %d staff", n, start.In(istZone).Format("15:04"), len(s.staff))
		}
	}
	for k := range outcome {
		if len(k) >= 5 && k[:5] == "OTHER" {
			t.Errorf("unexpected failure under load: %s (x%d)", k, outcome[k])
		}
	}
	// Nobody may be turned away from a time that was free the whole time. Bookings
	// only ever get added here (nothing is cancelled), so a time that is still
	// free on some staff member at the end was free throughout: anyone refused
	// it was refused wrongly.
	var dur time.Duration
	var sample struct{ S, E time.Time }
	_ = s.db.Raw(`SELECT start_at AS s, end_at AS e FROM bookings WHERE shop_id='shop_1' LIMIT 1`).Scan(&sample).Error
	dur = sample.E.Sub(sample.S)
	falseRejections := 0
	for _, want := range rejected {
		for _, staff := range s.staff {
			var n int
			_ = s.db.Raw(`SELECT COUNT(*) FROM bookings WHERE resource_id = ? AND start_at < ? AND end_at > ?
				AND status IN ('REQUESTED','CONFIRMED','CHECKED_IN','IN_SERVICE','COMPLETED')`, staff, want.Add(dur), want).Scan(&n).Error
			if n == 0 {
				falseRejections++
				break
			}
		}
	}
	t.Logf("%d people were told 'slot taken'; %d of those asked for a time that was still free on someone (should be 0)", len(rejected), falseRejections)
	if falseRejections > 0 {
		t.Errorf("%d customers were refused a time that was free", falseRejections)
	}
}

// People double-click or retry on a bad connection: the same request sent
// several times at once must make one booking.
func TestLoad_RetriesAndDoubleClicksMakeOneBooking(t *testing.T) {
	s := loadSetup(t, 4)
	svcID := s.serviceID(t)
	ctx := context.Background()
	const customers, repeats = 100, 5
	var wg sync.WaitGroup
	start := make(chan struct{})
	var other int64
	for c := 0; c < customers; c++ {
		for r := 0; r < repeats; r++ {
			wg.Add(1)
			go func(c int) {
				defer wg.Done()
				<-start
				_, err := s.uc.CreateBooking(ctx, ucinterfaces.CreateBookingInput{
					ShopID: "shop_1", ServiceIDs: []string{svcID}, Start: s.at(9+(c%10), 0),
					CustomerName: "Dup", CustomerPhone: fmt.Sprintf("+9188%08d", c),
					Source: domain.BookingSourceWeb, IdempotencyKey: fmt.Sprintf("dup-%d", c),
				})
				if err != nil && !errors.Is(err, usecase.ErrSlotTaken) {
					atomic.AddInt64(&other, 1)
					t.Logf("unexpected: %v", err)
				}
			}(c)
		}
	}
	close(start)
	wg.Wait()
	var rows int
	_ = s.db.Raw(`SELECT COUNT(*) FROM bookings WHERE shop_id='shop_1'`).Scan(&rows).Error
	var perKey []struct{ N int }
	_ = s.db.Raw(`SELECT COUNT(*) AS n FROM bookings WHERE shop_id='shop_1' GROUP BY idempotency_key HAVING COUNT(*) > 1`).Scan(&perKey).Error
	t.Logf("%d customers x %d identical requests => %d bookings (unexpected errors: %d)", customers, repeats, rows, other)
	if len(perKey) != 0 {
		t.Errorf("%d customers ended up with more than one booking from a repeated request", len(perKey))
	}
	if rows > customers {
		t.Errorf("%d bookings for %d customers", rows, customers)
	}
	if n := s.overlaps(t); n != 0 {
		t.Errorf("DOUBLE BOOKING: %d", n)
	}
}

// A mixed minute: 600 browsing, 300 booking, 100 cancelling their own
// bookings, all at once.
func TestLoad_MixedReadsBookingsAndCancels(t *testing.T) {
	s := loadSetup(t, 4)
	svcID := s.serviceID(t)
	ctx := context.Background()
	// 100 existing bookings to cancel.
	var existing []*domain.Booking
	for i := 0; i < 100; i++ {
		b, err := s.uc.CreateBooking(ctx, ucinterfaces.CreateBookingInput{
			ShopID: "shop_1", ServiceIDs: []string{svcID}, Start: s.at(9+(i/8), (i%8)*0),
			CustomerName: "Old", CustomerPhone: fmt.Sprintf("+9177%08d", i), Source: domain.BookingSourceWeb,
		})
		if err == nil {
			existing = append(existing, b)
		}
	}
	t.Logf("%d starting bookings", len(existing))
	var wg sync.WaitGroup
	start := make(chan struct{})
	var lat latencies
	var failures int64
	var mu sync.Mutex
	errs := map[string]int{}
	note := func(err error) {
		mu.Lock()
		errs[classify(err)]++
		mu.Unlock()
	}
	for i := 0; i < 600; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			t0 := time.Now()
			if _, err := s.uc.AvailableSlots(ctx, "shop_1", []string{svcID}, "", s.tomorrow); err != nil {
				atomic.AddInt64(&failures, 1)
			}
			lat.add(time.Since(t0))
		}()
	}
	for i := 0; i < 300; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			t0 := time.Now()
			_, err := s.uc.CreateBooking(ctx, ucinterfaces.CreateBookingInput{
				ShopID: "shop_1", ServiceIDs: []string{svcID}, Start: s.at(14+(i%6), (i%2)*30),
				CustomerName: "New", CustomerPhone: fmt.Sprintf("+9166%08d", i), Source: domain.BookingSourceWeb,
			})
			lat.add(time.Since(t0))
			note(err)
		}(i)
	}
	for _, b := range existing {
		wg.Add(1)
		go func(b *domain.Booking) {
			defer wg.Done()
			<-start
			t0 := time.Now()
			_, err := s.uc.Transition(ctx, b.ID, "shop_1", domain.BookingCancelledBySeller, domain.ActorSeller, "cancel", "load test")
			lat.add(time.Since(t0))
			if err != nil {
				note(fmt.Errorf("cancel: %w", err))
			}
		}(b)
	}
	t0 := time.Now()
	close(start)
	wg.Wait()
	t.Logf("%d requests in %v | %s | availability failures %d", 600+300+len(existing), time.Since(t0).Round(time.Millisecond), lat.summary(), failures)
	for k, v := range errs {
		t.Logf("  %-30s %d", k, v)
	}
	if failures > 0 {
		t.Errorf("%d availability reads failed under load", failures)
	}
	if n := s.overlaps(t); n != 0 {
		t.Errorf("DOUBLE BOOKING: %d", n)
	}
	for k := range errs {
		if len(k) >= 5 && (k[:5] == "OTHER" || k[:5] == "cance") {
			t.Errorf("unexpected failure under load: %s (x%d)", k, errs[k])
		}
	}
}

// One request at a time, so the cost of a single call can be read off: a
// booking that succeeds, one that loses the race, and one availability read.
func TestLoad_CostOfOneCall(t *testing.T) {
	s := loadSetup(t, 4)
	svcID := s.serviceID(t)
	ctx := context.Background()
	mk := func(i int, at time.Time) (time.Duration, error) {
		t0 := time.Now()
		_, err := s.uc.CreateBooking(ctx, ucinterfaces.CreateBookingInput{
			ShopID: "shop_1", ServiceIDs: []string{svcID}, Start: at,
			CustomerName: "C", CustomerPhone: fmt.Sprintf("+9155%08d", i), Source: domain.BookingSourceWeb,
		})
		return time.Since(t0), err
	}
	var ok, lost time.Duration
	for i := 0; i < 4; i++ {
		d, err := mk(i, s.at(10, 0))
		if err != nil {
			t.Fatal(err)
		}
		ok += d
	}
	for i := 4; i < 14; i++ {
		d, err := mk(i, s.at(10, 0)) // all 4 staff taken now
		if !errors.Is(err, usecase.ErrSlotTaken) {
			t.Fatalf("expected slot taken, got %v", err)
		}
		lost += d
	}
	t0 := time.Now()
	for i := 0; i < 10; i++ {
		_, _ = s.uc.AvailableSlots(ctx, "shop_1", []string{svcID}, "", s.tomorrow)
	}
	t.Logf("one booking that succeeds: %v | one that loses (409 + alternatives): %v | one availability read: %v",
		(ok / 4).Round(time.Millisecond), (lost / 10).Round(time.Millisecond), (time.Since(t0) / 10).Round(time.Millisecond))
}

// 1000 visitors open the booking page at once. The page loads a week of
// availability (7 days) plus the shop's config, so that is 7000 availability
// reads and 2000 config reads in one burst.
func TestLoad_1000VisitorsOpenThePage(t *testing.T) {
	s := loadSetup(t, 4)
	svcID := s.serviceID(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	start := make(chan struct{})
	var lat latencies
	var errs int64
	for v := 0; v < 1000; v++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			t0 := time.Now()
			var days sync.WaitGroup
			for d := 0; d < 7; d++ {
				days.Add(1)
				go func(d int) {
					defer days.Done()
					if _, err := s.uc.AvailableSlots(ctx, "shop_1", []string{svcID}, "", s.tomorrow.AddDate(0, 0, d)); err != nil {
						atomic.AddInt64(&errs, 1)
					}
				}(d)
			}
			days.Wait()
			lat.add(time.Since(t0))
		}()
	}
	t0 := time.Now()
	close(start)
	wg.Wait()
	t.Logf("1000 visitors x 7 days (= 7000 availability reads) in %v | page load per visitor: %s | errors %d",
		time.Since(t0).Round(time.Millisecond), lat.summary(), errs)
	if errs > 0 {
		t.Errorf("%d availability reads failed", errs)
	}
}
