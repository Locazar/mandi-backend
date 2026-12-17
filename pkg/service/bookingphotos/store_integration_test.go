//go:build integration

package bookingphotos

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testStore(t *testing.T) (*Store, *gorm.DB) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	down, _ := os.ReadFile("../../db/migrations/000080_booking_service_photos.down.sql")
	up, err := os.ReadFile("../../db/migrations/000080_booking_service_photos.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`CREATE TABLE IF NOT EXISTS booking_services (id varchar(32) primary key, shop_id varchar(32))`)
	db.Exec(string(down))
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatal(err)
	}
	return New(db), db
}

func TestPhotos_AddListDeleteAndOwnership(t *testing.T) {
	s, db := testStore(t)
	ctx := context.Background()
	shop, svc := fmt.Sprintf("shp-%d", time.Now().UnixNano()), fmt.Sprintf("svc-%d", time.Now().UnixNano())
	db.Exec(`INSERT INTO booking_services (id, shop_id) VALUES (?,?)`, svc, shop)

	if _, err := s.Add(ctx, "another-shop", svc, "k0"); err != ErrNotFound {
		t.Fatalf("other shop could add: %v", err)
	}
	a, err := s.Add(ctx, shop, svc, "a.jpg")
	if err != nil || a.SortOrder != 0 {
		t.Fatalf("first = %+v, %v", a, err)
	}
	b, _ := s.Add(ctx, shop, svc, "b.jpg")
	list, _ := s.List(ctx, []string{svc})
	if len(list[svc]) != 2 || list[svc][0].ObjectKey != "a.jpg" || list[svc][1].ObjectKey != "b.jpg" {
		t.Fatalf("list = %+v", list)
	}
	if _, err := s.Delete(ctx, "another-shop", svc, a.ID); err != ErrNotFound {
		t.Fatalf("other shop could delete: %v", err)
	}
	key, err := s.Delete(ctx, shop, svc, a.ID)
	if err != nil || key != "a.jpg" {
		t.Fatalf("delete = %q, %v", key, err)
	}
	c, _ := s.Add(ctx, shop, svc, "c.jpg")
	if c.SortOrder != b.SortOrder+1 {
		t.Fatalf("order after delete = %d", c.SortOrder)
	}
}

func TestPhotos_LimitHoldsUnderParallelUploads(t *testing.T) {
	s, db := testStore(t)
	ctx := context.Background()
	shop, svc := fmt.Sprintf("shp-%d", time.Now().UnixNano()), fmt.Sprintf("svc-%d", time.Now().UnixNano())
	db.Exec(`INSERT INTO booking_services (id, shop_id) VALUES (?,?)`, svc, shop)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, full := 0, 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.Add(ctx, shop, svc, fmt.Sprintf("p%d.jpg", i))
			mu.Lock()
			defer mu.Unlock()
			switch err {
			case nil:
				ok++
			case ErrLimit:
				full++
			default:
				t.Errorf("unexpected %v", err)
			}
		}(i)
	}
	wg.Wait()
	if ok != MaxPerService || full != 20-MaxPerService {
		t.Fatalf("ok=%d full=%d", ok, full)
	}
}
