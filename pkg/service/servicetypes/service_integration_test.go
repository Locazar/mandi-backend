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

// testDB builds the few tables this package reads, in a private schema that is
// dropped first, so each run starts clean and nothing else is touched.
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
	CREATE TABLE sub_type_attributes (
		id varchar(32) primary key, sub_category_id varchar(32) not null references sub_categories(id) on delete cascade,
		field_name varchar(50) not null, field_type varchar(20) not null
			check (field_type in ('dropdown','number','text','select','boolean')),
		is_required boolean not null default true, sort_order int not null default 0);
	CREATE TABLE sub_type_attribute_options (
		id varchar(32) primary key, sub_type_attribute_id varchar(32) not null references sub_type_attributes(id) on delete cascade,
		option_value varchar(50) not null, sort_order int not null default 0);
	CREATE TABLE booking_services (id varchar(32) primary key, shop_id varchar(32), sub_category_id varchar(32),
		updated_at timestamptz default now());
	-- The department is written the way a careless admin might: odd case, spaces.
	INSERT INTO departments VALUES ('d_srv',' SERVICES ',1), ('d_fash','Fashion',2);
	INSERT INTO categories VALUES ('c_hair','Hair',1), ('c_cloth','Clothes',2);
	INSERT INTO sub_categories (id, department_id, category_id, name, sort_order) VALUES
		('s_cut','d_srv','c_hair','Haircut',1),
		('s_color','d_srv','c_hair','Hair colour',2),
		('s_shirt','d_fash','c_cloth','Shirt',3);
	INSERT INTO shop_details VALUES ('shopA','adminA'), ('shopB','adminB');`
	if err := db.Exec(schema).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func TestServiceTypes(t *testing.T) {
	db := testDB(t)
	s := New(db)
	ctx := context.Background()
	now := time.Now()
	s.SetClock(func() time.Time { return now })

	// Service types are exactly the Services department's sub-categories.
	got, err := s.List(ctx)
	if err != nil || len(got) != 2 || !(got[0].Name == "Haircut" && got[1].Name == "Hair colour") ||
		got[0].DepartmentName != " SERVICES " || got[0].CategoryName != "Hair" {
		t.Fatalf("list: %+v %v", got, err)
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
	db.Exec(`UPDATE sub_categories SET is_active = true WHERE id = 's_color'`)
	s.Invalidate()
	if got, _ := s.List(ctx); len(got) != 2 {
		t.Fatalf("expected 2 after clearing, got %d", len(got))
	}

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
	if adm != "adminA" || dep != "d_srv" || cat != "c_hair" {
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
}
