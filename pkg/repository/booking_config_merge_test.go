package repository

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Saving one shop setting must not wipe the others (regression: toggling
// "Accepting bookings" erased booking.approvalMode, so Auto-confirm flipped
// back on by itself).
func TestUpsertOverride_MergesKeys(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&domain.BookingConfigOverride{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := &bookingConfigRepository{db: db}
	ctx := context.Background()
	shop := "shop_1"

	save := func(values map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(values)
		if err := repo.UpsertOverride(ctx, domain.BookingConfigOverride{
			Level: domain.ConfigLevelShop, RefID: &shop, Values: raw,
		}); err != nil {
			t.Fatalf("upsert %v: %v", values, err)
		}
	}
	load := func() map[string]any {
		t.Helper()
		var rows []domain.BookingConfigOverride
		if err := db.Find(&rows).Error; err != nil {
			t.Fatalf("find: %v", err)
		}
		if len(rows) != 1 {
			t.Fatalf("want 1 override row, got %d", len(rows))
		}
		out := map[string]any{}
		if err := json.Unmarshal(rows[0].Values, &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return out
	}

	// Seller turns Auto-confirm off, then flips "Accepting bookings".
	save(map[string]any{"booking.approvalMode": "REQUEST"})
	save(map[string]any{"booking.enabled": true})

	got := load()
	if got["booking.approvalMode"] != "REQUEST" {
		t.Fatalf("approvalMode wiped by a later save: %v", got)
	}
	if got["booking.enabled"] != true {
		t.Fatalf("enabled not saved: %v", got)
	}

	// Overwriting a key replaces just that key.
	save(map[string]any{"booking.approvalMode": "AUTO_CONFIRM"})
	got = load()
	if got["booking.approvalMode"] != "AUTO_CONFIRM" || got["booking.enabled"] != true {
		t.Fatalf("overwrite should touch only its key: %v", got)
	}

	// null removes a key (e.g. resuming after "paused until").
	save(map[string]any{"booking.pausedUntil": "2026-12-14T18:29:59Z"})
	save(map[string]any{"booking.pausedUntil": nil})
	got = load()
	if _, ok := got["booking.pausedUntil"]; ok {
		t.Fatalf("null should remove the key: %v", got)
	}
	if got["booking.enabled"] != true {
		t.Fatalf("removing one key must keep the rest: %v", got)
	}
}
