// Package accountdeletion closes a seller's account at their request (App
// Store and Play Store rules, DPDP). Deletion is immediate and anonymises
// rather than hard-deletes: the seller's personal data is wiped, the shop is
// taken offline, sessions and push tokens are removed, and the phone number
// is freed so it can sign up afresh. Rows other records point at (orders,
// invoices, bookings) are kept, so financial records the law requires stay
// intact.
package accountdeletion

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"
)

var (
	// ErrNoAccount: no account with this id.
	ErrNoAccount = errors.New("account not found")
	// ErrNotSeller: platform staff accounts cannot delete themselves here.
	ErrNotSeller = errors.New("only seller accounts can be deleted from the app")
)

// Store deletes accounts and answers whether an account is closed.
type Store struct {
	db  *gorm.DB
	now func() time.Time

	mu     sync.Mutex
	closed map[string]bool      // permanent: a deleted account never reopens
	open   map[string]time.Time // when an id was last seen open
	ttl    time.Duration
}

// New returns a Store on the shared connection pool.
func New(db *gorm.DB) *Store {
	return &Store{
		db:     db,
		now:    time.Now,
		closed: map[string]bool{},
		open:   map[string]time.Time{},
		ttl:    time.Minute,
	}
}

// PhonePlaceholder replaces a deleted account's phone number, so the number
// no longer finds this account and can register again.
func PhonePlaceholder(adminID string) string { return "deleted:" + adminID }

// Delete closes the seller account adminID. It is idempotent: deleting an
// already-deleted account succeeds without changing anything.
func (s *Store) Delete(ctx context.Context, adminID string) error {
	if adminID == "" {
		return ErrNoAccount
	}
	now := s.now()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var acc struct {
			Role      sql.NullString
			DeletedAt sql.NullTime
		}
		res := tx.Raw(`SELECT role, deleted_at FROM admins WHERE id = ? FOR UPDATE`, adminID).Scan(&acc)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNoAccount
		}
		if acc.DeletedAt.Valid {
			return nil
		}
		if acc.Role.Valid && acc.Role.String != "" && acc.Role.String != "seller" {
			return ErrNotSeller
		}

		steps := []struct {
			what string
			sql  string
			args []any
		}{
			{"account", `UPDATE admins SET
				mobile = ?, full_name = '', email = '', password = '',
				address_line1 = '', address_line2 = '', city = '', state = '',
				country = '', pincode = '', profile_image_url = '',
				latitude = 0, longitude = 0,
				bank_account_number = '', bank_ifsc = '', pan = '',
				aadhaar_last4 = '', aadhaar_verified = FALSE,
				status = 'inactive', updated_at = ?, deleted_at = ?
				WHERE id = ?`,
				[]any{PhonePlaceholder(adminID), now, now, adminID}},
			// The shop leaves the site (only 'active' shops are listed) and
			// loses everything that identifies the seller. The name stays so
			// past orders and enquiries still read sensibly.
			{"shop", `UPDATE shop_details SET
				shop_status = 'inactive', shop_verification_status = FALSE,
				owner_name = '', email = '', phone = '', whatsapp_share_link = '',
				shop_description = '', shop_image_url = '',
				address_line1 = '', address_line2 = '', pincode = '',
				latitude = 0, longitude = 0,
				shop_verification_docs = '', document_value = '', pan_number = '',
				pan_front_image_url = '', pan_back_image_url = '', itr_documents = '',
				bank_account_number = '', bank_ifsc = '',
				updated_at = ?, deleted_at = ?
				WHERE admin_id = ?`,
				[]any{now, now, adminID}},
			{"sessions", `DELETE FROM admin_refresh_sessions WHERE user_id = ? OR admin_id = ?`, []any{adminID, adminID}},
			{"device tokens", `DELETE FROM notification_device_tokens WHERE admin_id = ? AND owner_type = 'seller'`, []any{adminID}},
			{"push tokens", `DELETE FROM fcm_tokens WHERE owner_type <> 'user' AND (owner_id = ? OR owner_id IN (SELECT id FROM shop_details WHERE admin_id = ?))`, []any{adminID, adminID}},
		}
		for _, st := range steps {
			if err := tx.Exec(st.sql, st.args...).Error; err != nil {
				return fmt.Errorf("delete account %s: %s: %w", adminID, st.what, err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.closed[adminID] = true
	delete(s.open, adminID)
	s.mu.Unlock()
	return nil
}

// IsClosed reports whether id belongs to a deleted account. Ids that are not
// accounts (customers) are open. Open answers are cached briefly, so other
// server instances notice a deletion within a minute.
func (s *Store) IsClosed(ctx context.Context, id string) (bool, error) {
	if id == "" {
		return false, nil
	}
	now := s.now()
	s.mu.Lock()
	if s.closed[id] {
		s.mu.Unlock()
		return true, nil
	}
	if seen, ok := s.open[id]; ok && now.Sub(seen) < s.ttl {
		s.mu.Unlock()
		return false, nil
	}
	s.mu.Unlock()

	var deleted sql.NullBool
	err := s.db.WithContext(ctx).
		Raw(`SELECT deleted_at IS NOT NULL FROM admins WHERE id = ?`, id).
		Row().Scan(&deleted)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	closed := deleted.Valid && deleted.Bool

	s.mu.Lock()
	defer s.mu.Unlock()
	if closed {
		s.closed[id] = true
	} else {
		if len(s.open) > 100_000 { // bound memory; entries are only a cache
			s.open = map[string]time.Time{}
		}
		s.open[id] = now
	}
	return closed, nil
}
