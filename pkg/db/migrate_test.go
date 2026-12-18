package db

import (
	"fmt"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// TestMigrationSourcesLoad is a startup guard, not a nicety.
//
// golang-migrate's iofs source refuses to load a directory containing two
// migrations with the same version number, so a single duplicate makes
// RunMigrations fail and the API unable to boot — against every database, not
// just a fresh one. That is exactly what a duplicate 000027 did between
// 2026-07-16 and this fix, and nothing in the test suite noticed.
func TestMigrationSourcesLoad(t *testing.T) {
	if _, err := iofs.New(migrationsFS, "migrations"); err != nil {
		t.Fatalf("migrations source failed to load (duplicate version number?): %v", err)
	}
	if _, err := iofs.New(legacyMigrationsFS, "legacy_migrations"); err != nil {
		t.Fatalf("legacy_migrations source failed to load (duplicate version number?): %v", err)
	}
}

func TestMigrationsFSNotEmpty(t *testing.T) {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	var up bool
	for _, e := range entries {
		if e.Name() == "000001_baseline.up.sql" {
			up = true
		}
	}
	if !up {
		t.Fatal("baseline up migration not embedded")
	}
}

func TestLegacyMigrationsFSNotEmpty(t *testing.T) {
	entries, err := legacyMigrationsFS.ReadDir("legacy_migrations")
	if err != nil {
		t.Fatal(err)
	}
	var up bool
	for _, e := range entries {
		if e.Name() == "000001_legacy_backup_compat.up.sql" {
			up = true
		}
	}
	if !up {
		t.Fatal("legacy compatibility migration not embedded")
	}
}

// TestMigrationsAreContiguousAndPaired guards the failure that took the API
// down in production ("no migration found for version 87: read down for
// version 87 migrations: file does not exist"). A database records the highest
// version it applied; if that number later has no files in the code (deleted,
// or re-numbered after it was already run), the app cannot start. So every
// version from 1 up must exist exactly once, with both an up and a down file.
//
// A migration number that has been handed to anyone to run must never be
// deleted or reused: add a new, higher number instead.
func TestMigrationsAreContiguousAndPaired(t *testing.T) {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	type pair struct{ up, down int }
	byVersion := map[int]*pair{}
	max := 0
	for _, e := range entries {
		name := e.Name()
		var v int
		if _, err := fmt.Sscanf(name, "%06d_", &v); err != nil {
			t.Errorf("unexpected file in migrations: %s", name)
			continue
		}
		p := byVersion[v]
		if p == nil {
			p = &pair{}
			byVersion[v] = p
		}
		switch {
		case strings.HasSuffix(name, ".up.sql"):
			p.up++
		case strings.HasSuffix(name, ".down.sql"):
			p.down++
		default:
			t.Errorf("unexpected file in migrations: %s", name)
		}
		if v > max {
			max = v
		}
	}
	for v := 1; v <= max; v++ {
		p := byVersion[v]
		if p == nil {
			t.Errorf("version %d has no files", v)
			continue
		}
		if p.up != 1 || p.down != 1 {
			t.Errorf("version %d needs exactly one up and one down file (up=%d down=%d)", v, p.up, p.down)
		}
	}
	if max < 88 {
		t.Errorf("newest migration is %d; versions up to 88 have already been run and must stay", max)
	}
}
