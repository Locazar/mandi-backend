package bookingaccess

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// A seller's request to have booking management switched on for their shop
// (table booking_access_requests). The admin approves or declines it; approving
// turns booking_shop_access on for the shop and, optionally, sets its types.

const (
	RequestPending  = "pending"
	RequestApproved = "approved"
	RequestDeclined = "declined"

	maxNoteLen = 500
)

var (
	// ErrAlreadyAllowed: the shop already has booking — nothing to request.
	ErrAlreadyAllowed = errors.New("booking is already enabled for this shop")
	// ErrRequestNotFound: no such request.
	ErrRequestNotFound = errors.New("request not found")
	// ErrRequestDecided: the request was already approved or declined.
	ErrRequestDecided = errors.New("request was already decided")
)

// Request is one booking-management request.
type Request struct {
	ID        int64      `json:"id"`
	ShopID    string     `json:"shop_id"`
	Note      string     `json:"note"`
	Status    string     `json:"status"`
	AdminNote string     `json:"admin_note"`
	CreatedAt time.Time  `json:"created_at"`
	DecidedAt *time.Time `json:"decided_at"`
}

// RequestRow is a request with the shop details the admin needs.
type RequestRow struct {
	Request
	ShopName string `json:"shop_name"`
	City     string `json:"city"`
	Phone    string `json:"phone"`
	Allowed  bool   `json:"allowed"`
}

func cleanNote(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxNoteLen {
		s = string(r[:maxNoteLen])
	}
	return s
}

// CreateRequest records a pending request for the shop. If one is already
// pending it is returned unchanged (created = false), so a double tap never
// makes two. A shop that already has booking gets ErrAlreadyAllowed.
func (s *Store) CreateRequest(ctx context.Context, shopID, note string) (*Request, bool, error) {
	var allowed bool
	if err := s.db.WithContext(ctx).Raw(
		`SELECT COALESCE((SELECT allowed FROM booking_shop_access WHERE shop_id = ?), FALSE)`, shopID,
	).Scan(&allowed).Error; err != nil {
		return nil, false, err
	}
	if allowed {
		return nil, false, ErrAlreadyAllowed
	}
	res := s.db.WithContext(ctx).Exec(`
		INSERT INTO booking_access_requests (shop_id, note) VALUES (?, ?)
		ON CONFLICT (shop_id) WHERE status = 'pending' DO NOTHING`, shopID, cleanNote(note))
	if res.Error != nil {
		return nil, false, res.Error
	}
	r, err := s.LatestRequest(ctx, shopID)
	if err != nil {
		return nil, false, err
	}
	if r == nil {
		return nil, false, ErrRequestNotFound
	}
	return r, res.RowsAffected > 0, nil
}

// LatestRequest is the shop's most recent request, or nil if it never asked.
func (s *Store) LatestRequest(ctx context.Context, shopID string) (*Request, error) {
	var rows []Request
	if err := s.db.WithContext(ctx).Raw(`
		SELECT id, shop_id, note, status, admin_note, created_at, decided_at
		FROM booking_access_requests WHERE shop_id = ?
		ORDER BY created_at DESC, id DESC LIMIT 1`, shopID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// RequestFilter narrows the admin list. Status "" means every status.
type RequestFilter struct {
	Status string
	Limit  int
	Offset int
}

// ListRequests returns requests (pending first, newest first) with the total.
func (s *Store) ListRequests(ctx context.Context, f RequestFilter) ([]RequestRow, int64, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 25
	}
	where, args := "1=1", []any{}
	switch f.Status {
	case RequestPending, RequestApproved, RequestDeclined:
		where, args = "r.status = ?", append(args, f.Status)
	}
	from := ` FROM booking_access_requests r
		LEFT JOIN shop_details sd ON sd.id = r.shop_id
		LEFT JOIN booking_shop_access a ON a.shop_id = r.shop_id
		WHERE ` + where
	var total int64
	if err := s.db.WithContext(ctx).Raw(`SELECT COUNT(*)`+from, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []RequestRow
	if err := s.db.WithContext(ctx).Raw(`
		SELECT r.id, r.shop_id, r.note, r.status, r.admin_note, r.created_at, r.decided_at,
		       COALESCE(sd.shop_name, '') AS shop_name, COALESCE(sd.city, '') AS city,
		       COALESCE(sd.phone, '') AS phone, COALESCE(a.allowed, FALSE) AS allowed`+from+`
		ORDER BY (r.status = 'pending') DESC, r.created_at DESC, r.id DESC
		LIMIT ? OFFSET ?`, append(args, f.Limit, f.Offset)...).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	if rows == nil {
		rows = []RequestRow{}
	}
	return rows, total, nil
}

// DecideRequest approves or declines a pending request. Approving switches
// booking on for the shop in the same transaction, so the request never says
// "approved" while the shop is still off. Types, when given, are set after
// (the admin can always edit them on the shop row). Returns the request.
func (s *Store) DecideRequest(ctx context.Context, id int64, approve bool, adminNote, by string, types []string) (*Request, error) {
	status := RequestDeclined
	if approve {
		status = RequestApproved
	}
	var shopID string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cur []struct {
			ShopID string
			Status string
		}
		if err := tx.Raw(`SELECT shop_id, status FROM booking_access_requests WHERE id = ? FOR UPDATE`, id).
			Scan(&cur).Error; err != nil {
			return err
		}
		if len(cur) == 0 {
			return ErrRequestNotFound
		}
		if cur[0].Status != RequestPending {
			return ErrRequestDecided
		}
		shopID = cur[0].ShopID
		if err := tx.Exec(`
			UPDATE booking_access_requests
			SET status = ?, admin_note = ?, decided_by = ?, decided_at = NOW()
			WHERE id = ?`, status, cleanNote(adminNote), by, id).Error; err != nil {
			return err
		}
		if !approve {
			return nil
		}
		return tx.Exec(`
			INSERT INTO booking_shop_access (shop_id, allowed, updated_by, updated_at)
			VALUES (?, TRUE, ?, NOW())
			ON CONFLICT (shop_id) DO UPDATE
			SET allowed = TRUE, updated_by = EXCLUDED.updated_by, updated_at = NOW()`, shopID, by).Error
	})
	if err != nil {
		return nil, err
	}
	if approve {
		s.mu.Lock()
		delete(s.cache, shopID)
		s.mu.Unlock()
		if len(types) > 0 {
			if err := s.SetShopTypes(ctx, shopID, types, by); err != nil {
				return nil, err
			}
		}
	}
	return s.LatestRequest(ctx, shopID)
}

// PendingCount is the number of requests waiting for the admin.
func (s *Store) PendingCount(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Raw(
		`SELECT COUNT(*) FROM booking_access_requests WHERE status = 'pending'`).Scan(&n).Error
	return n, err
}
