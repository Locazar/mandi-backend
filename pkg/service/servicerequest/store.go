// Package servicerequest stores customers' booking requests for a service's
// booking type (table booking_service_requests, migration 000092): the
// customer asks ("Carpentry: Whole house furniture work, Sat morning, 3 BHK"),
// the seller accepts or declines, and an unanswered request expires.
package servicerequest

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

const (
	StatusPending   = "pending"
	StatusAccepted  = "accepted"
	StatusDeclined  = "declined"
	StatusCancelled = "cancelled"
	StatusExpired   = "expired"

	MaxDetailsLen = 1000
	MaxAddressLen = 300
	MaxNoteLen    = 300

	// A customer can send at most this many requests in 24 hours (all shops).
	MaxPerCustomerPerDay = 10
	// How far ahead a preferred date may be.
	MaxDaysAhead = 365
)

var (
	ErrTypeNotOffered  = errors.New("this shop doesn't take requests for that booking type")
	ErrInvalidDate     = errors.New("choose a date from today onwards, within a year")
	ErrInvalidWindow   = errors.New("choose morning, afternoon, evening or any time")
	ErrDetailsRequired = errors.New("please describe what you need")
	ErrTooMany         = errors.New("you've sent a lot of requests today; please try again tomorrow")
	ErrNotFound        = errors.New("request not found")
	ErrNotPending      = errors.New("this request was already answered, cancelled or has expired")
)

// Store is the raw-SQL store for booking requests.
type Store struct{ db *gorm.DB }

// New returns a Store on the shared connection pool.
func New(db *gorm.DB) *Store { return &Store{db: db} }

// Request is one booking request.
type Request struct {
	ID            int64      `json:"id"`
	ShopID        string     `json:"shop_id"`
	ShopName      string     `json:"shop_name,omitempty"`
	SubCategoryID string     `json:"sub_category_id"`
	RequestTypeID *string    `json:"request_type_id"`
	ServiceName   string     `json:"service_name"`
	TypeName      string     `json:"type_name"`
	CustomerID    string     `json:"-"`
	CustomerName  string     `json:"customer_name"`
	CustomerPhone string     `json:"customer_phone"`
	PreferredDate string     `json:"preferred_date"` // YYYY-MM-DD
	TimeWindow    string     `json:"time_window"`
	Details       string     `json:"details"`
	Address       string     `json:"address"`
	Guests        *int       `json:"guests"`
	BudgetMinor   *int64     `json:"budget_minor"`
	Status        string     `json:"status"`
	SellerNote    string     `json:"seller_note"`
	CreatedAt     time.Time  `json:"created_at"`
	DecidedAt     *time.Time `json:"decided_at"`
	ExpiresAt     time.Time  `json:"expires_at"`
}

// OfferedService is one of a shop's services that takes booking requests,
// with the types the shop accepts.
type OfferedService struct {
	SubCategoryID string        `json:"sub_category_id"`
	ServiceName   string        `json:"service_name"`
	CategoryName  string        `json:"category_name"`
	Types         []OfferedType `json:"types"`
}

// OfferedType is a booking type a customer can choose.
type OfferedType struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	IsOther bool   `json:"is_other"`
}

// Offered lists what a customer can send a bulk order request for at shopID:
// the active types the shop accepts, grouped by service, for the services the
// seller switched bulk orders on for (migration 000094).
func (s *Store) Offered(ctx context.Context, shopID string) ([]OfferedService, error) {
	var rows []struct {
		SubCategoryID string
		ServiceName   string
		CategoryName  string
		ID            string
		Name          string
		IsOther       bool
	}
	err := s.db.WithContext(ctx).Raw(`
		SELECT t.sub_category_id, sc.name AS service_name, COALESCE(c.name, '') AS category_name,
		       t.id, t.name, t.is_other
		FROM booking_shop_request_types a
		JOIN booking_request_types t ON t.id = a.request_type_id AND t.active
				 AND (t.shop_id IS NULL OR t.shop_id = a.shop_id)
		JOIN sub_categories sc ON sc.id = t.sub_category_id AND sc.is_active
		LEFT JOIN categories c ON c.id = sc.category_id
		JOIN booking_bulk_services b ON b.shop_id = a.shop_id
		     AND b.sub_category_id = t.sub_category_id AND b.enabled
		WHERE a.shop_id = ?
		ORDER BY sc.name, t.sort_order, t.name`, shopID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := []OfferedService{}
	idx := map[string]int{}
	for _, r := range rows {
		i, ok := idx[r.SubCategoryID]
		if !ok {
			i = len(out)
			idx[r.SubCategoryID] = i
			out = append(out, OfferedService{
				SubCategoryID: r.SubCategoryID, ServiceName: r.ServiceName, CategoryName: r.CategoryName,
			})
		}
		out[i].Types = append(out[i].Types, OfferedType{ID: r.ID, Name: r.Name, IsOther: r.IsOther})
	}
	return out, nil
}

// BulkRef marks one service at one shop that takes bulk order requests.
type BulkRef struct {
	ShopID        string `json:"shop_id"`
	SubCategoryID string `json:"sub_category_id"`
}

// MaxBulkBatch caps how many shops one BulkByShops call looks at.
const MaxBulkBatch = 60

// BulkByShops lists, across shopIDs, the services a customer can send a bulk
// order request for right now. Same rules as Offered (bulk switched on and at
// least one active accepted type), in one query, so a feed can badge them.
func (s *Store) BulkByShops(ctx context.Context, shopIDs []string) ([]BulkRef, error) {
	out := []BulkRef{}
	if len(shopIDs) == 0 {
		return out, nil
	}
	if len(shopIDs) > MaxBulkBatch {
		shopIDs = shopIDs[:MaxBulkBatch]
	}
	err := s.db.WithContext(ctx).Raw(`
		SELECT b.shop_id, b.sub_category_id
		FROM booking_bulk_services b
		JOIN sub_categories sc ON sc.id = b.sub_category_id AND sc.is_active
		WHERE b.enabled AND b.shop_id IN ?
		  AND EXISTS (
		      SELECT 1 FROM booking_shop_request_types a
		      JOIN booking_request_types t ON t.id = a.request_type_id AND t.active
		           AND (t.shop_id IS NULL OR t.shop_id = a.shop_id)
		      WHERE a.shop_id = b.shop_id AND t.sub_category_id = b.sub_category_id)
		ORDER BY b.shop_id, sc.name`, shopIDs).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CreateInput is what the customer sends. Name and phone are already cleaned.
type CreateInput struct {
	ShopID        string
	RequestTypeID string
	CustomerID    string
	CustomerName  string
	CustomerPhone string
	PreferredDate time.Time // a calendar date (time part ignored)
	Today         time.Time // the shop's local today, for validation
	TimeWindow    string
	Details       string
	Address       string
	Guests        *int
	BudgetMinor   *int64
	ExpiryHours   int
}

// Windows are the allowed time windows.
var Windows = map[string]bool{"morning": true, "afternoon": true, "evening": true, "any": true}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	return s
}

func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Create stores a new pending request. If the customer already has a pending
// request for the same shop, type and date, that one is returned instead
// (created=false), so a double tap never sends the seller two.
func (s *Store) Create(ctx context.Context, in CreateInput) (*Request, bool, error) {
	in.TimeWindow = strings.ToLower(strings.TrimSpace(in.TimeWindow))
	if in.TimeWindow == "" {
		in.TimeWindow = "any"
	}
	if !Windows[in.TimeWindow] {
		return nil, false, ErrInvalidWindow
	}
	d, today := dateOnly(in.PreferredDate), dateOnly(in.Today)
	if d.Before(today) || d.After(today.AddDate(0, 0, MaxDaysAhead)) {
		return nil, false, ErrInvalidDate
	}
	in.Details = clip(in.Details, MaxDetailsLen)
	if in.Details == "" {
		return nil, false, ErrDetailsRequired
	}
	in.Address = clip(in.Address, MaxAddressLen)
	if in.Guests != nil && *in.Guests <= 0 {
		in.Guests = nil
	}
	if in.BudgetMinor != nil && *in.BudgetMinor <= 0 {
		in.BudgetMinor = nil
	}
	if in.ExpiryHours < 1 {
		in.ExpiryHours = 48
	}

	var out *Request
	created := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The type must be one the shop accepts right now, on a service with
		// bulk orders switched on.
		var t struct {
			SubCategoryID string
			ServiceName   string
			TypeName      string
		}
		res := tx.Raw(`
			SELECT t.sub_category_id, sc.name AS service_name, t.name AS type_name
			FROM booking_shop_request_types a
			JOIN booking_request_types t ON t.id = a.request_type_id AND t.active
				 AND (t.shop_id IS NULL OR t.shop_id = a.shop_id)
			JOIN sub_categories sc ON sc.id = t.sub_category_id
			JOIN booking_bulk_services b ON b.shop_id = a.shop_id
		     AND b.sub_category_id = t.sub_category_id AND b.enabled
			WHERE a.shop_id = ? AND a.request_type_id = ?`, in.ShopID, in.RequestTypeID).Scan(&t)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrTypeNotOffered
		}

		// Serialise one customer's requests so the checks below can't race.
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext(?))`, "bsr:"+in.CustomerID).Error; err != nil {
			return err
		}
		var existing Request
		res = tx.Raw(selectCols+`
			WHERE r.customer_id = ? AND r.shop_id = ? AND r.request_type_id = ?
			  AND r.preferred_date = ? AND r.status = 'pending' AND r.expires_at > NOW()
			LIMIT 1`, in.CustomerID, in.ShopID, in.RequestTypeID, d.Format("2006-01-02")).Scan(&existing)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 {
			out = &existing
			return nil
		}
		var recent int64
		if err := tx.Raw(`
			SELECT COUNT(*) FROM booking_service_requests
			WHERE customer_id = ? AND created_at > NOW() - INTERVAL '24 hours'`, in.CustomerID).Scan(&recent).Error; err != nil {
			return err
		}
		if recent >= MaxPerCustomerPerDay {
			return ErrTooMany
		}

		var id int64
		if err := tx.Raw(`
			INSERT INTO booking_service_requests
				(shop_id, sub_category_id, request_type_id, service_name, type_name,
				 customer_id, customer_name, customer_phone, preferred_date, time_window,
				 details, address, guests, budget_minor, consent_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NOW(), NOW() + (? * INTERVAL '1 hour'))
			RETURNING id`,
			in.ShopID, t.SubCategoryID, in.RequestTypeID, clip(t.ServiceName, 80), clip(t.TypeName, 80),
			in.CustomerID, in.CustomerName, in.CustomerPhone, d.Format("2006-01-02"), in.TimeWindow,
			in.Details, in.Address, in.Guests, in.BudgetMinor, in.ExpiryHours).Scan(&id).Error; err != nil {
			return err
		}
		r, err := getByID(tx, id)
		if err != nil {
			return err
		}
		out, created = r, true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return out, created, nil
}

const selectCols = `
	SELECT r.id, r.shop_id, COALESCE(sd.shop_name, '') AS shop_name, r.sub_category_id, r.request_type_id,
	       r.service_name, r.type_name, r.customer_id, r.customer_name, r.customer_phone,
	       TO_CHAR(r.preferred_date, 'YYYY-MM-DD') AS preferred_date, r.time_window,
	       r.details, r.address, r.guests, r.budget_minor, r.status, r.seller_note,
	       r.created_at, r.decided_at, r.expires_at
	FROM booking_service_requests r
	LEFT JOIN shop_details sd ON sd.id = r.shop_id`

func getByID(tx *gorm.DB, id int64) (*Request, error) {
	var r Request
	res := tx.Raw(selectCols+` WHERE r.id = ?`, id).Scan(&r)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	return &r, nil
}

// ExpireDue marks pending requests past their expiry as expired and returns
// them, so the caller can tell the customers. Safe to call from any request
// path; each row is expired once.
func (s *Store) ExpireDue(ctx context.Context) ([]Request, error) {
	var ids []int64
	if err := s.db.WithContext(ctx).Raw(`
		UPDATE booking_service_requests SET status = 'expired', decided_at = NOW()
		WHERE status = 'pending' AND expires_at <= NOW()
		RETURNING id`).Scan(&ids).Error; err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var out []Request
	err := s.db.WithContext(ctx).Raw(selectCols+` WHERE r.id IN ?`, ids).Scan(&out).Error
	return out, err
}

// ListFilter selects a shop's requests.
type ListFilter struct {
	ShopID string
	Status string // "" = all; "open" = pending only
	Limit  int
}

// ListForShop returns a shop's requests, pending first, newest first.
func (s *Store) ListForShop(ctx context.Context, f ListFilter) ([]Request, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 100
	}
	q := selectCols + ` WHERE r.shop_id = ?`
	args := []any{f.ShopID}
	switch f.Status {
	case "", "all":
	case "open":
		q += ` AND r.status = 'pending'`
	default:
		q += ` AND r.status = ?`
		args = append(args, f.Status)
	}
	q += ` ORDER BY (r.status = 'pending') DESC, r.created_at DESC LIMIT ?`
	args = append(args, f.Limit)
	out := []Request{}
	err := s.db.WithContext(ctx).Raw(q, args...).Scan(&out).Error
	return out, err
}

// PendingCount is how many requests are waiting for the shop.
func (s *Store) PendingCount(ctx context.Context, shopID string) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM booking_service_requests
		WHERE shop_id = ? AND status = 'pending' AND expires_at > NOW()`, shopID).Scan(&n).Error
	return n, err
}

// ListForCustomer returns a customer's requests, newest first.
func (s *Store) ListForCustomer(ctx context.Context, customerID string, limit int) ([]Request, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	out := []Request{}
	err := s.db.WithContext(ctx).Raw(selectCols+`
		WHERE r.customer_id = ? ORDER BY r.created_at DESC LIMIT ?`, customerID, limit).Scan(&out).Error
	return out, err
}

// Decide accepts or declines a pending request of shopID.
func (s *Store) Decide(ctx context.Context, shopID string, id int64, accept bool, note string) (*Request, error) {
	status := StatusDeclined
	if accept {
		status = StatusAccepted
	}
	return s.transition(ctx, id, `shop_id = ?`, shopID, status, clip(note, MaxNoteLen))
}

// Cancel lets the customer withdraw their pending request.
func (s *Store) Cancel(ctx context.Context, customerID string, id int64) (*Request, error) {
	return s.transition(ctx, id, `customer_id = ?`, customerID, StatusCancelled, "")
}

func (s *Store) transition(ctx context.Context, id int64, ownerCond, owner, status, note string) (*Request, error) {
	var out *Request
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cur struct {
			Status  string
			Expired bool
		}
		res := tx.Raw(`
			SELECT status, (expires_at <= NOW()) AS expired FROM booking_service_requests
			WHERE id = ? AND `+ownerCond+` FOR UPDATE`, id, owner).Scan(&cur)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		if cur.Status != StatusPending || cur.Expired {
			return ErrNotPending
		}
		if err := tx.Exec(`
			UPDATE booking_service_requests
			SET status = ?, seller_note = CASE WHEN ? = '' THEN seller_note ELSE ? END, decided_at = NOW()
			WHERE id = ?`, status, note, note, id).Error; err != nil {
			return err
		}
		r, err := getByID(tx, id)
		out = r
		return err
	})
	return out, err
}
