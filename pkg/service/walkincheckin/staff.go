package walkincheckin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Staff access: a private, expiring link the manager shares so staff who do
// not have the seller app can see and seat walk-in guests. The link only ever
// reaches one shop, and only the actions the staff board offers.

const (
	MinLinkTTL = time.Hour
	MaxLinkTTL = 90 * 24 * time.Hour
	// A wrong PIN this many times locks the link for LockFor.
	MaxPinFailures = 5
	LockFor        = 10 * time.Minute
)

var (
	ErrLinkInvalid  = errors.New("link not found")
	ErrLinkExpired  = errors.New("link expired")
	ErrPinRequired  = errors.New("pin required")
	ErrPinWrong     = errors.New("pin wrong")
	ErrLocked       = errors.New("link locked")
	ErrHandled      = errors.New("already handled")
	pinRe           = regexp.MustCompile(`^\d{4,6}$`)
	errBadLinkInput = errors.New("invalid link settings")
)

// StaffLink is what the manager sees about the shop's staff link.
type StaffLink struct {
	ID         int64      `json:"id"`
	ShopID     string     `json:"-"`
	Token      string     `json:"token"`
	HasPIN     bool       `json:"has_pin"`
	ExpiresAt  time.Time  `json:"expires_at"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

// ErrBadLink is returned for settings the manager cannot use.
func ErrBadLink() error { return errBadLinkInput }

func pinHash(token, pin string) string {
	if pin == "" {
		return ""
	}
	h := sha256.Sum256([]byte("wic-pin:" + token + ":" + pin))
	return hex.EncodeToString(h[:])
}

// CreateLink replaces the shop's staff link with a new one that lasts ttl.
// pin is optional (4 to 6 digits). The old link stops working at once.
func (s *Service) CreateLink(ctx context.Context, shopID, by string, ttl time.Duration, pin string) (*StaffLink, error) {
	pin = strings.TrimSpace(pin)
	if ttl < MinLinkTTL || ttl > MaxLinkTTL || (pin != "" && !pinRe.MatchString(pin)) {
		return nil, errBadLinkInput
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(raw)
	now := s.now()
	var out StaffLink
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`UPDATE walkin_staff_links SET revoked_at = ? WHERE shop_id = ? AND revoked_at IS NULL`, now, shopID).Error; err != nil {
			return err
		}
		return tx.Raw(`
			INSERT INTO walkin_staff_links (shop_id, token, pin_hash, expires_at, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?)
			RETURNING id, shop_id, token, (pin_hash <> '') AS has_pin, expires_at, created_at, last_used_at`,
			shopID, token, pinHash(token, pin), now.Add(ttl), by, now).Scan(&out).Error
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ActiveLink is the shop's current link, or nil when there is none.
func (s *Service) ActiveLink(ctx context.Context, shopID string) (*StaffLink, error) {
	var rows []StaffLink
	err := s.db.WithContext(ctx).Raw(`
		SELECT id, shop_id, token, (pin_hash <> '') AS has_pin, expires_at, created_at, last_used_at
		FROM walkin_staff_links
		WHERE shop_id = ? AND revoked_at IS NULL AND expires_at > ?
		ORDER BY id DESC LIMIT 1`, shopID, s.now()).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// RevokeLink switches the shop's staff link off.
func (s *Service) RevokeLink(ctx context.Context, shopID string) error {
	return s.db.WithContext(ctx).Exec(
		`UPDATE walkin_staff_links SET revoked_at = ? WHERE shop_id = ? AND revoked_at IS NULL`, s.now(), shopID).Error
}

// Auth checks a staff link (and its PIN, when set) and returns the shop it
// opens plus the link id. It is the one door every staff request goes through.
func (s *Service) Auth(ctx context.Context, token, pin string) (shopID string, linkID int64, err error) {
	if len(token) < 32 || len(token) > 64 {
		return "", 0, ErrLinkInvalid
	}
	var rows []struct {
		ID          int64
		ShopID      string
		PinHash     string
		PinFailures int
		LockedUntil *time.Time
		ExpiresAt   time.Time
		RevokedAt   *time.Time
	}
	db := s.db.WithContext(ctx)
	if err = db.Raw(`SELECT id, shop_id, pin_hash, pin_failures, locked_until, expires_at, revoked_at
		FROM walkin_staff_links WHERE token = ?`, token).Scan(&rows).Error; err != nil {
		return "", 0, err
	}
	if len(rows) == 0 || rows[0].RevokedAt != nil {
		return "", 0, ErrLinkInvalid
	}
	l, now := rows[0], s.now()
	if !l.ExpiresAt.After(now) {
		return "", 0, ErrLinkExpired
	}
	if l.LockedUntil != nil && l.LockedUntil.After(now) {
		return "", 0, ErrLocked
	}
	if l.PinHash != "" {
		pin = strings.TrimSpace(pin)
		if pin == "" {
			return "", 0, ErrPinRequired
		}
		if subtle.ConstantTimeCompare([]byte(pinHash(token, pin)), []byte(l.PinHash)) != 1 {
			fails := l.PinFailures + 1
			if fails >= MaxPinFailures {
				_ = db.Exec(`UPDATE walkin_staff_links SET pin_failures = 0, locked_until = ? WHERE id = ?`, now.Add(LockFor), l.ID).Error
				return "", 0, ErrLocked
			}
			_ = db.Exec(`UPDATE walkin_staff_links SET pin_failures = ? WHERE id = ?`, fails, l.ID).Error
			return "", 0, ErrPinWrong
		}
		if l.PinFailures > 0 {
			_ = db.Exec(`UPDATE walkin_staff_links SET pin_failures = 0 WHERE id = ?`, l.ID).Error
		}
	}
	// At most one write a minute per link, however often the board refreshes.
	_ = db.Exec(`UPDATE walkin_staff_links SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`,
		now, l.ID, now.Add(-time.Minute)).Error
	return l.ShopID, l.ID, nil
}

// StaffLogEntry is one thing staff did, for the manager to see.
type StaffLogEntry struct {
	StaffName string    `json:"staff_name"`
	Action    string    `json:"action"`
	Ref       string    `json:"ref"`
	CreatedAt time.Time `json:"created_at"`
}

// Log records a staff action.
func (s *Service) Log(ctx context.Context, shopID, staff, action, ref string) {
	_ = s.db.WithContext(ctx).Exec(
		`INSERT INTO walkin_staff_log (shop_id, staff_name, action, ref, created_at) VALUES (?, ?, ?, ?, ?)`,
		shopID, clean(staff, MaxName), action, clean(ref, 64), s.now()).Error
}

// RecentLog is the shop's latest staff actions, newest first.
func (s *Service) RecentLog(ctx context.Context, shopID string, limit int) ([]StaffLogEntry, error) {
	if limit < 1 || limit > 200 {
		limit = 50
	}
	out := []StaffLogEntry{}
	err := s.db.WithContext(ctx).Raw(`
		SELECT staff_name, action, ref, created_at FROM walkin_staff_log
		WHERE shop_id = ? ORDER BY id DESC LIMIT ?`, shopID, limit).Scan(&out).Error
	return out, err
}

// Claim takes a waiting guest for staff to seat. Only one staff member can:
// the second gets ErrHandled with the first one's name in the returned row.
func (s *Service) Claim(ctx context.Context, shopID string, id int64, staff string) (*Checkin, error) {
	var rows []Checkin
	if err := s.db.WithContext(ctx).Raw(`
		UPDATE walkin_checkins SET status = 'attended', served_by = ?, updated_at = ?
		WHERE id = ? AND shop_id = ? AND status = 'waiting' RETURNING *`,
		clean(staff, MaxName), s.now(), id, shopID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 1 {
		return &rows[0], nil
	}
	var cur []Checkin
	if err := s.db.WithContext(ctx).Raw(`SELECT * FROM walkin_checkins WHERE id = ? AND shop_id = ?`, id, shopID).Scan(&cur).Error; err != nil {
		return nil, err
	}
	if len(cur) == 0 {
		return nil, ErrNotFound
	}
	return &cur[0], ErrHandled
}

// Release undoes a Claim when the guest could not be seated after all.
func (s *Service) Release(ctx context.Context, shopID string, id int64) {
	_ = s.db.WithContext(ctx).Exec(`
		UPDATE walkin_checkins SET status = 'waiting', served_by = '', updated_at = ?
		WHERE id = ? AND shop_id = ? AND booking_id IS NULL`, s.now(), id, shopID).Error
}

// SetSeated records the table booking a claimed guest was seated with.
func (s *Service) SetSeated(ctx context.Context, shopID string, id, bookingID int64, party int) {
	_ = s.db.WithContext(ctx).Exec(`
		UPDATE walkin_checkins SET booking_id = ?, party_size = ?, updated_at = ? WHERE id = ? AND shop_id = ?`,
		bookingID, party, s.now(), id, shopID).Error
}
