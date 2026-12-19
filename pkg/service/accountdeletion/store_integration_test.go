//go:build integration

package accountdeletion

import (
	"context"
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Needs a database migrated with the real schema (admins, shop_details,
// admin_refresh_sessions, notification_device_tokens, fcm_tokens). Uses ids
// prefixed "it_" and removes them afterwards.
func TestIntegration_DeleteSellerAccount(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	must := func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	cleanup := func() {
		db.Exec(`DELETE FROM fcm_tokens WHERE owner_id LIKE 'it_%'`)
		db.Exec(`DELETE FROM notification_device_tokens WHERE admin_id LIKE 'it_%'`)
		db.Exec(`DELETE FROM admin_refresh_sessions WHERE user_id LIKE 'it_%'`)
		db.Exec(`DELETE FROM shop_details WHERE id LIKE 'it_%'`)
		db.Exec(`DELETE FROM admins WHERE id LIKE 'it_%'`)
	}
	cleanup()
	t.Cleanup(cleanup)

	must(`INSERT INTO admins (id, user_name, full_name, email, mobile, city, pan, role, status, created_at)
		VALUES ('it_seller','seller1234','Ravi Sharma','ravi@example.com','9876543210','Jaipur','ENC','', 'active', now()),
		       ('it_staff','staff','Ops','ops@example.com','9000000000','Jaipur','','support_staff','active', now()),
		       ('it_other','seller9999','Other','o@example.com','9111111111','Kota','','', 'active', now())`)
	must(`INSERT INTO shop_details (id, admin_id, shop_name, owner_name, phone, email, address_line1, city, shop_status, shop_verification_status, pan_number, created_at)
		VALUES ('it_shop','it_seller','Sharma Store','Ravi Sharma','9876543210','ravi@example.com','12 MG Road','Jaipur','active', TRUE, 'ENC', now()),
		       ('it_shop2','it_other','Other Store','Other','9111111111','o@example.com','1 Rd','Kota','active', TRUE, '', now())`)
	must(`INSERT INTO admin_refresh_sessions (token_id, user_id, admin_id, user_type, refresh_token, expire_at)
		VALUES ('it_t1','it_seller','it_seller','admin','r', now() + interval '1 day'),
		       ('it_t2','it_other','it_other','admin','r', now() + interval '1 day')`)
	must(`INSERT INTO notification_device_tokens (id, owner_id, shop_id, admin_id, owner_type, token)
		VALUES ('it_d1','it_seller','it_shop','it_seller','seller','it_tok1'),
		       ('it_d2','it_other','it_shop2','it_other','seller','it_tok2')`)
	must(`INSERT INTO fcm_tokens (id, token, owner_id, owner_type) VALUES
		('it_f1','it_ftok1','it_seller','seller'), ('it_f2','it_ftok2','it_shop','shop'),
		('it_f3','it_ftok3','it_other','seller')`)

	s := New(db)
	ctx := context.Background()

	if closed, err := s.IsClosed(ctx, "it_seller"); err != nil || closed {
		t.Fatalf("before delete: closed=%v err=%v", closed, err)
	}
	if err := s.Delete(ctx, "it_staff"); err != ErrNotSeller {
		t.Fatalf("staff account must be refused, got %v", err)
	}
	if err := s.Delete(ctx, "it_missing"); err != ErrNoAccount {
		t.Fatalf("missing account: %v", err)
	}
	if err := s.Delete(ctx, "it_seller"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "it_seller"); err != nil {
		t.Fatalf("second delete must be a no-op: %v", err)
	}

	var acc struct {
		Mobile, FullName, Email, Pan, Status string
		Deleted                              bool
	}
	db.Raw(`SELECT mobile, full_name, email, pan, status, deleted_at IS NOT NULL AS deleted FROM admins WHERE id='it_seller'`).Scan(&acc)
	if acc.Mobile != "deleted:it_seller" || acc.FullName != "" || acc.Email != "" || acc.Pan != "" || acc.Status != "inactive" || !acc.Deleted {
		t.Fatalf("account not anonymised: %+v", acc)
	}
	var shop struct {
		ShopName, OwnerName, Phone, AddressLine1, ShopStatus, PanNumber string
		ShopVerificationStatus, Deleted                                 bool
	}
	db.Raw(`SELECT shop_name, owner_name, phone, address_line1, shop_status, pan_number, shop_verification_status, deleted_at IS NOT NULL AS deleted FROM shop_details WHERE id='it_shop'`).Scan(&shop)
	if shop.ShopStatus != "inactive" || shop.OwnerName != "" || shop.Phone != "" || shop.AddressLine1 != "" || shop.PanNumber != "" || shop.ShopVerificationStatus || !shop.Deleted || shop.ShopName != "Sharma Store" {
		t.Fatalf("shop not taken down: %+v", shop)
	}
	count := func(q string) int64 {
		var n int64
		db.Raw(q).Scan(&n)
		return n
	}
	if n := count(`SELECT count(*) FROM admin_refresh_sessions WHERE user_id='it_seller'`); n != 0 {
		t.Fatalf("sessions left: %d", n)
	}
	if n := count(`SELECT count(*) FROM notification_device_tokens WHERE admin_id='it_seller'`); n != 0 {
		t.Fatalf("device tokens left: %d", n)
	}
	if n := count(`SELECT count(*) FROM fcm_tokens WHERE owner_id IN ('it_seller','it_shop')`); n != 0 {
		t.Fatalf("push tokens left: %d", n)
	}
	// Nobody else is touched.
	if n := count(`SELECT count(*) FROM admin_refresh_sessions WHERE user_id='it_other'`) +
		count(`SELECT count(*) FROM notification_device_tokens WHERE admin_id='it_other'`) +
		count(`SELECT count(*) FROM fcm_tokens WHERE owner_id='it_other'`) +
		count(`SELECT count(*) FROM shop_details WHERE id='it_shop2' AND shop_status='active' AND phone='9111111111'`) +
		count(`SELECT count(*) FROM admins WHERE id='it_other' AND mobile='9111111111' AND deleted_at IS NULL`); n != 5 {
		t.Fatalf("other seller was affected: %d of 5 rows intact", n)
	}

	// The phone no longer finds the deleted account.
	if n := count(`SELECT count(*) FROM admins WHERE mobile='9876543210'`); n != 0 {
		t.Fatalf("phone still matches: %d", n)
	}
	// A fresh Store (another server instance) sees it as closed.
	if closed, err := New(db).IsClosed(ctx, "it_seller"); err != nil || !closed {
		t.Fatalf("other instance: closed=%v err=%v", closed, err)
	}
	if closed, err := New(db).IsClosed(ctx, "usr_customer_not_admin"); err != nil || closed {
		t.Fatalf("non-account id: closed=%v err=%v", closed, err)
	}
}
