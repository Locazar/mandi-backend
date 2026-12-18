//go:build integration

package servicetypes

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// testDB builds the few tables this package reads, in a private schema, then
// applies the real migration 000087 on top. The schema is dropped first, so
// each run starts clean and nothing else in the database is touched.
func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DROP SCHEMA IF EXISTS st_test CASCADE`, `CREATE SCHEMA st_test`} {
		if err := admin.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := gorm.Open(postgres.Open(dsn+sep+"search_path=st_test"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(`DROP SCHEMA IF EXISTS st_test CASCADE`) })

	schema := `
	CREATE TABLE departments (id varchar(32) primary key, name text, sort_order int default 0);
	CREATE TABLE categories (id varchar(32) primary key, name text, sort_order int default 0);
	CREATE TABLE sub_categories (
		id varchar(32) primary key,
		department_id varchar(32) not null references departments(id),
		category_id varchar(32) not null references categories(id),
		name varchar(50) not null, sort_order int not null default 0,
		is_active boolean not null default true, image_url text, icon varchar(255));
	CREATE TABLE shop_details (id varchar(32) primary key, admin_id varchar(32));
	CREATE TABLE shop_departments (
		id varchar(32) primary key, admin_id varchar(32) not null, shop_id varchar(32) not null,
		department_id varchar(32) not null, category_id varchar(32) not null, sub_category_id varchar(32) not null,
		created_at timestamptz not null default now(), updated_at timestamptz not null default now());
	CREATE UNIQUE INDEX uidx_sd ON shop_departments (shop_id, department_id, category_id, sub_category_id);
	INSERT INTO departments VALUES ('d1','Beauty',1);
	INSERT INTO categories VALUES ('c1','Hair',1);
	INSERT INTO sub_categories (id, department_id, category_id, name, sort_order) VALUES
		('s_cut','d1','c1','Haircut',1), ('s_color','d1','c1','Hair colour',2), ('s_shirt','d1','c1','Shirt',3);
	INSERT INTO shop_details VALUES ('shopA','adminA'), ('shopB','adminB');`
	if err := db.Exec(schema).Error; err != nil {
		t.Fatal(err)
	}
	up, err := os.ReadFile("../../db/migrations/000087_service_kind.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	// The migration must be safe to run twice.
	for i := 0; i < 2; i++ {
		if err := db.Exec(string(up)).Error; err != nil {
			t.Fatalf("migration run %d: %v", i+1, err)
		}
	}
	return db
}

func TestServiceTypes(t *testing.T) {
	db := testDB(t)
	s := New(db)
	ctx := context.Background()
	now := time.Now()
	s.SetClock(func() time.Time { return now })

	// Every existing row defaults to a product, so nothing is a service yet.
	if got, err := s.List(ctx); err != nil || len(got) != 0 {
		t.Fatalf("nothing is a service yet: %v %v", got, err)
	}

	// The admin marks two sub-categories as services.
	for _, id := range []string{"s_cut", "s_color"} {
		if err := s.SetKind(ctx, id, KindService); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.List(ctx)
	if err != nil || len(got) != 2 || !got[0].Active || got[0].Name != "Haircut" || got[0].DepartmentName != "Beauty" || got[0].CategoryName != "Hair" {
		t.Fatalf("list: %+v %v", got, err)
	}

	// Bad input is refused; unknown ids are reported.
	if err := s.SetKind(ctx, "s_cut", "bogus"); !errors.Is(err, ErrBadKind) {
		t.Fatalf("bad kind: %v", err)
	}
	if err := s.SetKind(ctx, "nope", KindService); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
	if err := db.Exec(`UPDATE sub_categories SET kind = 'bogus' WHERE id = 's_shirt'`).Error; err == nil {
		t.Fatal("the database must refuse an unknown kind")
	}

	// The list is cached: a change made behind its back is not seen until the
	// time limit ends or it is cleared.
	db.Exec(`UPDATE sub_categories SET is_active = false WHERE id = 's_color'`)
	if got, _ := s.List(ctx); len(got) != 2 {
		t.Fatalf("expected the cached list, got %d", len(got))
	}
	now = now.Add(CatalogTTL + time.Second)
	if got, _ := s.List(ctx); len(got) != 1 {
		t.Fatalf("expected a fresh list after the time limit, got %d", len(got))
	}

	// An admin save clears the cache at once.
	db.Exec(`UPDATE sub_categories SET is_active = true WHERE id = 's_color'`)
	if err := s.SetKind(ctx, "s_shirt", KindService); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.List(ctx); len(got) != 3 {
		t.Fatalf("expected 3 after an admin save, got %d", len(got))
	}
	_ = s.SetKind(ctx, "s_shirt", KindProduct)

	// Get never uses the cache, and refuses products and switched-off types.
	if _, err := s.Get(ctx, "s_cut"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "s_shirt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a product is not a service type: %v", err)
	}
	db.Exec(`UPDATE sub_categories SET is_active = false WHERE id = 's_cut'`)
	if _, err := s.Get(ctx, "s_cut"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a switched-off type must not be addable: %v", err)
	}
	db.Exec(`UPDATE sub_categories SET is_active = true WHERE id = 's_cut'`)

	// Attach links the shop once, however often it is called.
	for i := 0; i < 3; i++ {
		if err := s.Attach(ctx, "shopA", "s_cut"); err != nil {
			t.Fatalf("attach %d: %v", i, err)
		}
	}
	var n int64
	db.Raw(`SELECT COUNT(*) FROM shop_departments WHERE shop_id='shopA' AND sub_category_id='s_cut'`).Scan(&n)
	if n != 1 {
		t.Fatalf("expected 1 link, got %d", n)
	}
	var adm, dep, cat string
	db.Raw(`SELECT admin_id, department_id, category_id FROM shop_departments WHERE shop_id='shopA'`).Row().Scan(&adm, &dep, &cat)
	if adm != "adminA" || dep != "d1" || cat != "c1" {
		t.Fatalf("link fields: %s %s %s", adm, dep, cat)
	}
	// A product, an unknown type and an unknown shop are refused, with no row.
	for _, c := range [][2]string{{"shopA", "s_shirt"}, {"shopA", "nope"}, {"ghost", "s_cut"}} {
		if err := s.Attach(ctx, c[0], c[1]); !errors.Is(err, ErrNotFound) {
			t.Fatalf("attach %v: %v", c, err)
		}
	}
	db.Raw(`SELECT COUNT(*) FROM shop_departments`).Scan(&n)
	if n != 1 {
		t.Fatalf("no extra rows expected, got %d", n)
	}

	// Admin list: filter by name and by kind.
	rows, err := s.AdminList(ctx, "colour", "", 0)
	if err != nil || len(rows) != 1 || rows[0].Name != "Hair colour" {
		t.Fatalf("admin list by name: %+v %v", rows, err)
	}
	rows, _ = s.AdminList(ctx, "", KindProduct, 0)
	if len(rows) != 1 || rows[0].Name != "Shirt" {
		t.Fatalf("admin list by kind: %+v", rows)
	}

	// The migration reverses cleanly.
	down, _ := os.ReadFile("../../db/migrations/000087_service_kind.down.sql")
	if err := db.Exec(string(down)).Error; err != nil {
		t.Fatalf("down: %v", err)
	}
}
