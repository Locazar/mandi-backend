// Package walkincheckin keeps the walk-in list that fills up when customers
// scan a shop's QR code and leave their details. It is deliberately separate
// from the appointment and table-booking engines: it only records who is
// here, so it can never move or block a booking.
package walkincheckin

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Statuses of a check-in.
const (
	StatusWaiting   = "waiting"
	StatusAttended  = "attended"
	StatusDismissed = "dismissed"
)

// Limits. The name, query and occasion are optional free text, so they are
// trimmed and capped; the caps match the columns.
const (
	MaxName     = 80
	MaxQuery    = 500
	MaxOccasion = 80
	MaxParty    = 50
	// DedupeWindow: the same phone scanning again within this window updates
	// its waiting entry instead of adding a second one.
	DedupeWindow = 12 * time.Hour
	// MaxPerShopPerHour stops one shop's list being flooded.
	MaxPerShopPerHour = 1000
	// ListLimit is the most rows one list call returns.
	ListLimit = 200
	// WaitingWindow: a guest who scanned longer ago than this has left, so
	// they no longer count as waiting or crowd out today's guests.
	WaitingWindow = 12 * time.Hour
)

var (
	ErrNoShop   = errors.New("shop not found")
	ErrNotFound = errors.New("check-in not found")
	ErrBadInput = errors.New("invalid input")
	ErrBusy     = errors.New("too many check-ins right now")
)

// Checkin is one customer who scanned the QR.
type Checkin struct {
	ID        int64     `json:"id"`
	ShopID    string    `json:"shop_id"`
	Name      string    `json:"name"`
	Phone     string    `json:"phone"`
	Query     string    `json:"query"`
	Occasion  string    `json:"occasion"`
	PartySize *int      `json:"party_size,omitempty"`
	ServedBy  string    `json:"served_by,omitempty"`
	BookingID *int64    `json:"booking_id,omitempty"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Service reads and writes check-ins.
type Service struct {
	db  *gorm.DB
	now func() time.Time
}

func New(db *gorm.DB) *Service { return &Service{db: db, now: time.Now} }

// SetClock replaces the clock (tests).
func (s *Service) SetClock(f func() time.Time) { s.now = f }

func clean(v string, max int) string {
	v = strings.Join(strings.Fields(v), " ")
	r := []rune(v)
	if len(r) > max {
		r = r[:max]
	}
	return string(r)
}

// Submit records a customer's check-in. phone must already be normalised.
func (s *Service) Submit(ctx context.Context, shopID, name, phone, query, occasion string, party int) (*Checkin, error) {
	shopID = strings.TrimSpace(shopID)
	if shopID == "" || phone == "" {
		return nil, ErrBadInput
	}
	name, query, occasion = clean(name, MaxName), clean(query, MaxQuery), clean(occasion, MaxOccasion)
	var partyArg any // optional; only a sensible number is kept
	if party >= 1 && party <= MaxParty {
		partyArg = party
	}
	now := s.now()

	var out Checkin
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var exists int
		if err := tx.Raw(`SELECT COUNT(*) FROM shop_details WHERE id = ?`, shopID).Scan(&exists).Error; err != nil {
			return err
		}
		if exists == 0 {
			return ErrNoShop
		}
		// One scan at a time per shop+phone, so a double tap cannot add two.
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext(?))`, "wic:"+shopID+"|"+phone).Error; err != nil {
			return err
		}
		var rows []Checkin
		if err := tx.Raw(`
			SELECT * FROM walkin_checkins
			WHERE shop_id = ? AND phone = ? AND status = 'waiting' AND created_at > ?
			ORDER BY id DESC LIMIT 1`, shopID, phone, now.Add(-DedupeWindow)).Scan(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 1 {
			// Same person again: keep their place, refresh what they wrote.
			if name == "" {
				name = rows[0].Name
			}
			if query == "" {
				query = rows[0].Query
			}
			if occasion == "" {
				occasion = rows[0].Occasion
			}
			return tx.Raw(`
				UPDATE walkin_checkins SET name = ?, query = ?, occasion = ?, party_size = COALESCE(?::int, party_size), updated_at = ?
				WHERE id = ? RETURNING *`, name, query, occasion, partyArg, now, rows[0].ID).Scan(&out).Error
		}
		var recent int
		if err := tx.Raw(`SELECT COUNT(*) FROM walkin_checkins WHERE shop_id = ? AND created_at > ?`,
			shopID, now.Add(-time.Hour)).Scan(&recent).Error; err != nil {
			return err
		}
		if recent >= MaxPerShopPerHour {
			return ErrBusy
		}
		return tx.Raw(`
			INSERT INTO walkin_checkins (shop_id, name, phone, query, occasion, party_size, status, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?::int, 'waiting', ?, ?) RETURNING *`,
			shopID, name, phone, query, occasion, partyArg, now, now).Scan(&out).Error
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// List returns a shop's check-ins. "waiting" is everyone still to be seen,
// oldest first; "done" is those attended or dismissed in the last 24 hours,
// newest first. waiting is the count of people still waiting.
func (s *Service) List(ctx context.Context, shopID, which string) (items []Checkin, waiting int, err error) {
	db := s.db.WithContext(ctx)
	since := s.now().Add(-WaitingWindow)
	if err = db.Raw(`SELECT COUNT(*) FROM walkin_checkins WHERE shop_id = ? AND status = 'waiting' AND created_at > ?`, shopID, since).Scan(&waiting).Error; err != nil {
		return nil, 0, err
	}
	items = []Checkin{}
	if which == "done" {
		err = db.Raw(`
			SELECT * FROM walkin_checkins
			WHERE shop_id = ? AND status <> 'waiting' AND updated_at > ?
			ORDER BY updated_at DESC, id DESC LIMIT ?`, shopID, s.now().Add(-24*time.Hour), ListLimit).Scan(&items).Error
	} else {
		err = db.Raw(`
			SELECT * FROM walkin_checkins WHERE shop_id = ? AND status = 'waiting' AND created_at > ?
			ORDER BY created_at, id LIMIT ?`, shopID, since, ListLimit).Scan(&items).Error
	}
	if err != nil {
		return nil, 0, err
	}
	return items, waiting, nil
}

// Act moves a check-in: "attend", "dismiss" or "reopen". It only touches the
// shop's own rows, and repeating an action is harmless.
func (s *Service) Act(ctx context.Context, shopID string, id int64, action string) (*Checkin, error) {
	var to string
	switch action {
	case "attend":
		to = StatusAttended
	case "dismiss":
		to = StatusDismissed
	case "reopen":
		to = StatusWaiting
	default:
		return nil, ErrBadInput
	}
	var rows []Checkin
	err := s.db.WithContext(ctx).Raw(`
		UPDATE walkin_checkins SET status = ?, updated_at = ?
		WHERE id = ? AND shop_id = ? RETURNING *`, to, s.now(), id, shopID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0], nil
}

// ShopName returns the shop's name and city, used to build its public address.
func (s *Service) ShopName(ctx context.Context, shopID string) (name, city string, err error) {
	var rows []struct{ Name, City string }
	if err = s.db.WithContext(ctx).Raw(
		`SELECT COALESCE(shop_name,'') AS name, COALESCE(city,'') AS city FROM shop_details WHERE id = ?`, shopID,
	).Scan(&rows).Error; err != nil {
		return "", "", err
	}
	if len(rows) == 0 {
		return "", "", ErrNoShop
	}
	return rows[0].Name, rows[0].City, nil
}

// Retention: how long finished data is kept.
const (
	KeepCheckins = 90 * 24 * time.Hour
	KeepLog      = 90 * 24 * time.Hour
	KeepLinks    = 30 * 24 * time.Hour
)

// Purge deletes old check-ins, staff activity and dead staff links, a small
// batch at a time so it never holds the database for long. It returns how
// many rows it removed.
func (s *Service) Purge(ctx context.Context) (int64, error) {
	now := s.now()
	var total int64
	for _, q := range []struct {
		sql string
		arg time.Time
	}{
		{`DELETE FROM walkin_checkins WHERE id IN (SELECT id FROM walkin_checkins WHERE created_at < ? AND status <> 'waiting' LIMIT 2000)`, now.Add(-KeepCheckins)},
		{`DELETE FROM walkin_staff_log WHERE id IN (SELECT id FROM walkin_staff_log WHERE created_at < ? LIMIT 2000)`, now.Add(-KeepLog)},
		{`DELETE FROM walkin_staff_links WHERE id IN (SELECT id FROM walkin_staff_links WHERE LEAST(expires_at, COALESCE(revoked_at, expires_at)) < ? LIMIT 2000)`, now.Add(-KeepLinks)},
	} {
		res := s.db.WithContext(ctx).Exec(q.sql, q.arg)
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
	}
	return total, nil
}
