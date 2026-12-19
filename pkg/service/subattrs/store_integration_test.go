//go:build integration

package subattrs

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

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
	for _, q := range []string{`DROP SCHEMA IF EXISTS sa_test CASCADE`, `CREATE SCHEMA sa_test`} {
		if err := admin.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := gorm.Open(postgres.Open(dsn+sep+"search_path=sa_test"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(`DROP SCHEMA IF EXISTS sa_test CASCADE`) })
	if err := db.Exec(`
	CREATE TABLE sub_type_attributes (
		id varchar(32) primary key, sub_category_id varchar(32) not null,
		field_name varchar(50) not null, field_type varchar(20) not null,
		is_required boolean not null default true, sort_order int not null default 0);
	CREATE TABLE sub_type_attribute_options (
		id varchar(32) primary key,
		sub_type_attribute_id varchar(32) not null references sub_type_attributes(id) on delete cascade,
		option_value varchar(50) not null, sort_order int not null default 0);
	INSERT INTO sub_type_attributes VALUES
		('a_size','sub1','Size','dropdown',true,2),
		('a_brand','sub1','Brand','input',false,1),
		('a_col','sub1','Colour','dropdown',true,3),
		('a_other','sub2','Weight','number',true,1);
	INSERT INTO sub_type_attribute_options VALUES
		('o3','a_size','L',3), ('o1','a_size','S',1), ('o2','a_size','M',2),
		('o4','a_col','Red',1);`).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func TestGet(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	s := New(db)
	clock := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return clock })

	got, err := s.Get(ctx, "sub1")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, a := range got {
		names = append(names, a.FieldName)
	}
	if strings.Join(names, ",") != "Brand,Size,Colour" {
		t.Fatalf("order: %v", names)
	}
	if len(got[0].Options) != 0 || got[0].Options == nil {
		t.Fatalf("input field should have an empty, non-nil option list: %#v", got[0].Options)
	}
	opts := []string{}
	for _, o := range got[1].Options {
		opts = append(opts, o.OptionValue)
	}
	if strings.Join(opts, ",") != "S,M,L" || got[1].FieldType != "dropdown" || !got[1].IsRequired {
		t.Fatalf("size: %+v", got[1])
	}
	if got[2].Options[0].OptionValue != "Red" {
		t.Fatalf("colour: %+v", got[2])
	}

	// Unknown sub-category: an empty list, not an error.
	if none, err := s.Get(ctx, "nope"); err != nil || none == nil || len(none) != 0 {
		t.Fatalf("unknown: %v %v", none, err)
	}

	// Served from memory: a DB change is not seen until invalidated or expired.
	db.Exec(`INSERT INTO sub_type_attribute_options VALUES ('o5','a_col','Blue',2)`)
	cached, _ := s.Get(ctx, "sub1")
	if len(cached[2].Options) != 1 {
		t.Fatal("expected the cached answer")
	}
	// Callers get a copy: changing it never changes the cache.
	cached[2].Options[0].OptionValue = "changed"
	again, _ := s.Get(ctx, "sub1")
	if again[2].Options[0].OptionValue != "Red" {
		t.Fatal("cache was changed through a returned slice")
	}

	s.Invalidate()
	fresh, _ := s.Get(ctx, "sub1")
	if len(fresh[2].Options) != 2 {
		t.Fatalf("after invalidate: %+v", fresh[2].Options)
	}

	// Expires after TTL.
	db.Exec(`UPDATE sub_type_attributes SET field_name='Shade' WHERE id='a_col'`)
	clock = clock.Add(TTL - time.Second)
	if a, _ := s.Get(ctx, "sub1"); a[2].FieldName != "Colour" {
		t.Fatal("should still be cached just before TTL")
	}
	clock = clock.Add(2 * time.Second)
	if a, _ := s.Get(ctx, "sub1"); a[2].FieldName != "Shade" {
		t.Fatal("should reload after TTL")
	}

	// Other sub-categories are separate entries.
	if w, _ := s.Get(ctx, "sub2"); len(w) != 1 || w[0].FieldName != "Weight" {
		t.Fatalf("sub2: %+v", w)
	}
}
