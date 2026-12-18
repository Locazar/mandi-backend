//go:build integration

package walkincheckin

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 10,000 guests check in on one day, from 25 restaurants, while staff and
// managers keep refreshing their lists. The pool is capped at 10 connections
// to mimic a tight production database.
func TestLoad_TenThousandCheckinsInADay(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(10)
	mig := func(n string) string { b, _ := os.ReadFile("../../db/migrations/" + n); return string(b) }
	db.Exec(`CREATE TABLE IF NOT EXISTS shop_details (id varchar(32) primary key, shop_name text, city text)`)
	db.Exec(mig("000086_walkin_staff.down.sql"))
	db.Exec(mig("000085_walkin_checkins.down.sql"))
	for _, n := range []string{"000085_walkin_checkins.up.sql", "000086_walkin_staff.up.sql"} {
		if err := db.Exec(mig(n)).Error; err != nil {
			t.Fatal(err)
		}
	}
	const shops, guests, workers = 25, 10000, 60
	prefix := fmt.Sprintf("ld%d-", time.Now().UnixNano()%1e6)
	for i := 0; i < shops; i++ {
		db.Exec(`INSERT INTO shop_details (id, shop_name) VALUES (?, 'S')`, fmt.Sprintf("%s%d", prefix, i))
	}
	svc := New(db)
	ctx := context.Background()

	var failed, reads atomic.Int64
	var wg sync.WaitGroup
	jobs := make(chan int)
	start := time.Now()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				shop := fmt.Sprintf("%s%d", prefix, i%shops)
				phone := fmt.Sprintf("+9198%08d", i)
				if _, err := svc.Submit(ctx, shop, "Guest", phone, "table by the window", "Birthday", 4); err != nil {
					failed.Add(1)
					t.Log("submit:", err)
				}
			}
		}()
	}
	// Meanwhile managers and staff refresh the lists.
	stop := make(chan struct{})
	var rw sync.WaitGroup
	for r := 0; r < 20; r++ {
		rw.Add(1)
		go func(r int) {
			defer rw.Done()
			shop := fmt.Sprintf("%s%d", prefix, r%shops)
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, _, err := svc.List(ctx, shop, "waiting"); err != nil {
					failed.Add(1)
				}
				reads.Add(1)
				time.Sleep(20 * time.Millisecond)
			}
		}(r)
	}
	for i := 0; i < guests; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	took := time.Since(start)
	close(stop)
	rw.Wait()

	var n int64
	db.Raw(`SELECT COUNT(*) FROM walkin_checkins WHERE shop_id LIKE ?`, prefix+"%").Scan(&n)
	t.Logf("%d check-ins in %s (%.0f/s) with %d list reads running alongside, %d failures", n, took.Round(time.Millisecond), float64(guests)/took.Seconds(), reads.Load(), failed.Load())
	if failed.Load() != 0 {
		t.Fatalf("%d operations failed", failed.Load())
	}
	// Each shop gets 400 in an hour: all under the 1000/hour cap, so none are refused.
	if n != guests {
		t.Fatalf("stored %d of %d", n, guests)
	}
	// A list never returns more than the cap, however many are waiting (the
	// count is still the true number).
	items, waiting, err := svc.List(ctx, prefix+"0", "waiting")
	if err != nil || len(items) != ListLimit || waiting != 400 {
		t.Fatalf("list: %d items, %d waiting, %v", len(items), waiting, err)
	}
	// And a popular day does not slow the indexed list noticeably.
	t0 := time.Now()
	for i := 0; i < 200; i++ {
		_, _, _ = svc.List(ctx, prefix+"1", "waiting")
	}
	t.Logf("200 list reads: %s", time.Since(t0).Round(time.Millisecond))

	// Guests who scanned yesterday and left no longer count as waiting.
	db.Exec(`UPDATE walkin_checkins SET created_at = NOW() - INTERVAL '20 hours' WHERE shop_id = ?`, prefix+"2")
	if items, waiting, _ := svc.List(ctx, prefix+"2", "waiting"); len(items) != 0 || waiting != 0 {
		t.Fatalf("stale guests must not be listed: %d items, %d waiting", len(items), waiting)
	}
}
