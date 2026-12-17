package tablebooking

import (
	"context"
	"fmt"
	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
	"strings"
	"sync"
	"time"
)

// ── Admin access (per shop) ────────────────────────────────────────────────

var (
	accessMu    sync.Mutex
	accessCache = map[string]accessEntry{}
)

type accessEntry struct {
	allowed bool
	at      time.Time
}

// Allowed reports whether the admin enabled table booking for the shop. A
// database fault keeps the last known answer, and otherwise answers "no".
func (s *Service) Allowed(ctx context.Context, shopID string) bool {
	if shopID == "" {
		return false
	}
	// With feature entitlements installed they decide: the admin's choice for
	// the shop, else the subscription plan.
	if shopfeatures.Installed() {
		return shopfeatures.Enabled(ctx, shopID, shopfeatures.TableBooking)
	}
	accessMu.Lock()
	e, ok := accessCache[shopID]
	accessMu.Unlock()
	if ok && s.now().Sub(e.at) < 30*time.Second {
		return e.allowed
	}
	var rows []bool
	if err := s.db.WithContext(ctx).Raw(`SELECT allowed FROM table_booking_shop_access WHERE shop_id = ?`, shopID).Scan(&rows).Error; err != nil {
		return ok && e.allowed
	}
	allowed := len(rows) > 0 && rows[0]
	accessMu.Lock()
	accessCache[shopID] = accessEntry{allowed: allowed, at: s.now()}
	accessMu.Unlock()
	return allowed
}

// SetAllowed switches table booking on or off for a shop (admin).
func (s *Service) SetAllowed(ctx context.Context, shopID string, allowed bool, by string) error {
	err := s.db.WithContext(ctx).Exec(`
		INSERT INTO table_booking_shop_access (shop_id, allowed, updated_by, updated_at)
		VALUES (?,?,?,NOW())
		ON CONFLICT (shop_id) DO UPDATE SET allowed = EXCLUDED.allowed, updated_by = EXCLUDED.updated_by, updated_at = NOW()`,
		shopID, allowed, by).Error
	accessMu.Lock()
	delete(accessCache, shopID)
	accessMu.Unlock()
	if err == nil {
		// Table booking is a feature like the others; the admin's switch is its
		// override for this shop. Turning it on also gives the rest of the
		// restaurant features, as before features could be sold apart.
		if st := shopfeatures.Default(); st != nil {
			for _, k := range []string{shopfeatures.TableBooking, shopfeatures.TableBilling, shopfeatures.TableReviews, shopfeatures.TableWalkInReserve} {
				if !allowed && k != shopfeatures.TableBooking {
					continue
				}
				v := allowed
				if e := st.SetOverride(ctx, shopID, k, &v, by); e != nil {
					err = e
				}
			}
		}
		s.audit(ctx, by, "access.set", "shop", shopID, nil, map[string]bool{"allowed": allowed})
	}
	return err
}

// AccessRow is one shop in the admin list.
type AccessRow struct {
	ShopID  string `json:"shop_id"`
	Name    string `json:"name"`
	City    string `json:"city"`
	Allowed bool   `json:"allowed"`
}

// ListAccess lists shops for the admin, optionally filtered by name/city.
func (s *Service) ListAccess(ctx context.Context, search string, onlyAllowed bool, limit, offset int) ([]AccessRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q := `SELECT sd.id AS shop_id, COALESCE(sd.shop_name,'') AS name, COALESCE(sd.city,'') AS city,
	             COALESCE(a.allowed, FALSE) AS allowed
	      FROM shop_details sd LEFT JOIN table_booking_shop_access a ON a.shop_id = sd.id WHERE 1=1`
	args := []any{}
	if t := strings.TrimSpace(search); t != "" {
		q += ` AND (sd.shop_name ILIKE ? OR sd.city ILIKE ?)`
		args = append(args, "%"+t+"%", "%"+t+"%")
	}
	if onlyAllowed {
		q += ` AND COALESCE(a.allowed, FALSE)`
	}
	q += ` ORDER BY allowed DESC, sd.shop_name LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	var rows []AccessRow
	err := s.db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error
	if rows == nil {
		rows = []AccessRow{}
	}
	return rows, err
}

// ── Seller views ────────────────────────────────────────────────────────────

// maskPhone hides all but the last 4 digits.
func maskPhone(p string) string {
	if len(p) <= 4 {
		return p
	}
	return strings.Repeat("•", len(p)-4) + p[len(p)-4:]
}

// ListForDay is the Today screen: the day's bookings in slot order. Guest
// phone numbers are masked once the booking ended more than 24 hours ago.
func (s *Service) ListForDay(ctx context.Context, shopID, date string) ([]Booking, error) {
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return nil, newErr(CodeInvalidInput, "Date must look like 2026-12-31")
	}
	var rows []bookingRow
	if err := s.db.WithContext(ctx).Raw(bookingSelect+`
		WHERE b.shop_id = ? AND i.slot_date = ?::date
		ORDER BY i.slot_time, b.id`, shopID, date).Scan(&rows).Error; err != nil {
		return nil, err
	}
	flags := s.noShowFlags(ctx, rows)
	out := make([]Booking, 0, len(rows))
	for _, r := range rows {
		b := r.booking()
		if s.now().After(r.StartsAt.Add(24 * time.Hour)) {
			b.CustomerPhone = maskPhone(b.CustomerPhone)
		}
		b.NoShowFlag = flags[r.CustomerPhone]
		out = append(out, b)
	}
	return out, nil
}

// noShowFlags marks guests with 3+ no-shows in the last 90 days.
func (s *Service) noShowFlags(ctx context.Context, rows []bookingRow) map[string]bool {
	out := map[string]bool{}
	phones := []string{}
	seen := map[string]bool{}
	for _, r := range rows {
		if r.CustomerPhone != "" && !seen[r.CustomerPhone] {
			seen[r.CustomerPhone] = true
			phones = append(phones, r.CustomerPhone)
		}
	}
	if len(phones) == 0 {
		return out
	}
	var hits []string
	err := s.db.WithContext(ctx).Raw(`
		SELECT customer_phone FROM table_bookings
		WHERE customer_phone IN ? AND status = 'NO_SHOW' AND created_at > ?
		GROUP BY customer_phone HAVING COUNT(*) >= ?`,
		phones, s.now().AddDate(0, 0, -NoShowFlagDays), NoShowFlagCount).Scan(&hits).Error
	if err != nil {
		return out
	}
	for _, p := range hits {
		out[p] = true
	}
	return out
}

// SellerCancelPenalty reports whether the restaurant cancelled more than 2
// confirmed bookings in the last 30 days (a ranking penalty flag).
func (s *Service) SellerCancelPenalty(ctx context.Context, shopID string) (bool, error) {
	var n int
	err := s.db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM table_booking_events e JOIN table_bookings b ON b.id = e.booking_id
		WHERE b.shop_id = ? AND e.to_status = 'CANCELLED_BY_SELLER' AND e.from_status = 'CONFIRMED'
		  AND e.at > ?`, shopID, s.now().AddDate(0, 0, -SellerCancelDays)).Scan(&n).Error
	return n > SellerCancelLimit, err
}

// MyBookings lists a customer's bookings: "upcoming" or "past".
func (s *Service) MyBookings(ctx context.Context, customerID, which string) ([]Booking, error) {
	if customerID == "" {
		return []Booking{}, nil
	}
	cond, order := `AND `+startsAtSQL+` >= ? AND b.status IN ('PENDING_SELLER','CONFIRMED','ARRIVED','SEATED')`, `ASC`
	if which == "past" {
		cond = `AND NOT (` + startsAtSQL + ` >= ? AND b.status IN ('PENDING_SELLER','CONFIRMED','ARRIVED','SEATED'))`
		order = `DESC`
	}
	var rows []bookingRow
	// Upcoming includes a booking until its slot starts 2h ago, so "now serving"
	// bookings do not vanish mid-meal.
	if err := s.db.WithContext(ctx).Raw(bookingSelect+` WHERE b.customer_id = ? `+cond+`
		ORDER BY `+startsAtSQL+` `+order+` LIMIT 100`, customerID, s.now().Add(-2*time.Hour)).Scan(&rows).Error; err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	reviewed := s.reviewedSet(ctx, ids)
	canReview := map[string]bool{}
	out := make([]Booking, 0, len(rows))
	for _, r := range rows {
		b := r.booking()
		b.Reviewed = reviewed[r.ID]
		if r.Status == StatusCompleted && !b.Reviewed {
			on, known := canReview[r.ShopID]
			if !known {
				on = s.ReviewsEnabled(ctx, r.ShopID)
				canReview[r.ShopID] = on
			}
			b.CanReview = on
		}
		out = append(out, b)
	}
	return out, nil
}

// GetByCode returns a booking by its short code, for its owner.
func (s *Service) GetOwned(ctx context.Context, id int64, customerID string) (*Booking, error) {
	r, err := s.loadBooking(s.db.WithContext(ctx), id)
	if err != nil {
		return nil, err
	}
	if r.CustomerID != customerID {
		return nil, newErr(CodeNotFound, "Booking not found")
	}
	b := r.booking()
	return &b, nil
}

// DayReport is one row of the seller report.
type DayReport struct {
	Date          string `json:"date"`
	Bookings      int    `json:"bookings"`
	Covers        int    `json:"covers"`
	NoShows       int    `json:"no_shows"`
	Cancellations int    `json:"cancellations"`
}

// Report summarises bookings, covers, no-shows and cancellations by day.
func (s *Service) Report(ctx context.Context, shopID, from, to string) ([]DayReport, error) {
	if _, err := time.Parse("2006-01-02", from); err != nil {
		return nil, newErr(CodeInvalidInput, "From must look like 2026-12-01")
	}
	if _, err := time.Parse("2006-01-02", to); err != nil {
		return nil, newErr(CodeInvalidInput, "To must look like 2026-12-31")
	}
	var rows []DayReport
	err := s.db.WithContext(ctx).Raw(`
		SELECT i.slot_date::text AS date,
		  COUNT(*) FILTER (WHERE b.status NOT IN ('CANCELLED_BY_CUSTOMER','CANCELLED_BY_SELLER','DECLINED','EXPIRED','NO_SHOW')) AS bookings,
		  COALESCE(SUM(b.party_size) FILTER (WHERE b.status NOT IN ('CANCELLED_BY_CUSTOMER','CANCELLED_BY_SELLER','DECLINED','EXPIRED','NO_SHOW')), 0) AS covers,
		  COUNT(*) FILTER (WHERE b.status = 'NO_SHOW') AS no_shows,
		  COUNT(*) FILTER (WHERE b.status IN ('CANCELLED_BY_CUSTOMER','CANCELLED_BY_SELLER')) AS cancellations
		FROM table_bookings b JOIN table_slot_inventory i ON i.id = b.slot_id
		WHERE b.shop_id = ? AND i.slot_date BETWEEN ?::date AND ?::date
		GROUP BY i.slot_date ORDER BY i.slot_date`, shopID, from, to).Scan(&rows).Error
	if rows == nil {
		rows = []DayReport{}
	}
	return rows, err
}

// SetBill records what the restaurant billed for a visit. It can be entered
// while the guests are seated or after the visit is completed, and corrected
// later; amountMinor is in paise.
func (s *Service) SetBill(ctx context.Context, bookingID int64, shopID string, amountMinor int64, actor string) (*Booking, error) {
	if err := s.requireFeature(ctx, shopID, shopfeatures.TableBilling, "Billing"); err != nil {
		return nil, err
	}
	if amountMinor <= 0 || amountMinor > MaxBillMinor {
		return nil, newErr(CodeInvalidInput, "Enter the bill amount, up to ₹10,00,000")
	}
	res := s.db.WithContext(ctx).Exec(`
		UPDATE table_bookings SET bill_amount_minor = ?, updated_at = NOW()
		WHERE id = ? AND shop_id = ? AND status IN ('SEATED','COMPLETED')`, amountMinor, bookingID, shopID)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		r, err := s.loadBooking(s.db.WithContext(ctx), bookingID)
		if err != nil || r.ShopID != shopID {
			return nil, newErr(CodeNotFound, "Booking not found")
		}
		return nil, newErr(CodeInvalidTransition, "You can enter the bill once the guests are seated")
	}
	s.audit(ctx, actor, "bill.set", "booking", fmt.Sprint(bookingID), nil, map[string]any{"amount_minor": amountMinor})
	r, err := s.loadBooking(s.db.WithContext(ctx), bookingID)
	if err != nil {
		return nil, err
	}
	b := r.booking()
	return &b, nil
}
