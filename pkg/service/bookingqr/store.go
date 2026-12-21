// Package bookingqr keeps a shop's "Book appointment" QR: a row in qr_codes
// (the dynamic QR system) tagged with shop_id, whose target is the shop's web
// booking page. The printed QR encodes the branded short link /r/<code>; a
// phone camera follows the normal 302, while the customer app scanner resolves
// the code to the shop with Lookup.
package bookingqr

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/shoplink"
	"github.com/rohit221990/mandi-backend/pkg/usecase"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	// ErrNoShop: the shop does not exist.
	ErrNoShop = shoplink.ErrNoShop
	// ErrNotFound: unknown, inactive, expired or deleted code, or a code that
	// is not an appointment QR.
	ErrNotFound = errors.New("appointment qr not found")
)

const maxAttempts = 5

// QR is the seller-facing view of a shop's appointment QR.
type QR struct {
	Code     string
	ShopID   string
	ShopName string
}

// Resolved is what the customer-app scanner gets for a scanned code.
type Resolved struct {
	ShopID   string `json:"shop_id"`
	ShopName string `json:"shop_name"`
	Slug     string `json:"slug,omitempty"`
}

type Store struct {
	db    *gorm.DB
	links *shoplink.Store
}

func New(db *gorm.DB) *Store { return &Store{db: db, links: shoplink.New(db)} }

// GetOrCreate returns the shop's appointment QR, creating it on first use.
// Race-safe: the partial unique index on (shop_id) plus ON CONFLICT DO NOTHING
// means concurrent callers all end up reading the same row.
func (s *Store) GetOrCreate(ctx context.Context, shopID string) (QR, error) {
	link, err := s.links.ForShop(ctx, shopID)
	if err != nil {
		return QR{}, err
	}
	var name string
	if err := s.db.WithContext(ctx).Raw(
		`SELECT COALESCE(shop_name,'') FROM shop_details WHERE id = ?`, shopID,
	).Scan(&name).Error; err != nil {
		return QR{}, err
	}

	for i := 0; i < maxAttempts; i++ {
		row, found, err := s.byShop(ctx, shopID)
		if err != nil {
			return QR{}, err
		}
		if found {
			// Keep the destination current if the shop's address changed.
			if row.TargetURL != link.BookingURL {
				if err := s.db.WithContext(ctx).Model(&domain.QRCode{}).
					Where("id = ? AND deleted_at IS NULL", row.ID).
					Updates(map[string]interface{}{"target_url": link.BookingURL, "updated_at": time.Now()}).Error; err != nil {
					return QR{}, fmt.Errorf("refresh appointment qr target: %w", err)
				}
			}
			return QR{Code: row.ShortCode, ShopID: shopID, ShopName: name}, nil
		}

		code, err := usecase.GenerateShortCode()
		if err != nil {
			return QR{}, err
		}
		title := "Appointment QR"
		if name != "" {
			title = "Appointment QR - " + name
		}
		if len(title) > 150 {
			title = title[:150]
		}
		sid := shopID
		qr := domain.QRCode{
			ID:        domain.NewID(domain.PrefixQRCode),
			ShortCode: code,
			Title:     title,
			TargetURL: link.BookingURL,
			IsActive:  true,
			ShopID:    &sid,
		}
		// Conflict on the one-per-shop index is expected under a race: do
		// nothing and re-read. A short_code collision (vanishingly rare)
		// surfaces as an error; retry with a fresh code.
		err = s.db.WithContext(ctx).Omit("ShortURL", "QRImageURL").
			Clauses(clause.OnConflict{
				Columns:     []clause.Column{{Name: "shop_id"}},
				TargetWhere: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "shop_id IS NOT NULL AND deleted_at IS NULL"}}},
				DoNothing:   true,
			}).Create(&qr).Error
		if err != nil && i == maxAttempts-1 {
			return QR{}, fmt.Errorf("create appointment qr: %w", err)
		}
	}
	return QR{}, errors.New("could not create appointment qr")
}

func (s *Store) byShop(ctx context.Context, shopID string) (domain.QRCode, bool, error) {
	var rows []domain.QRCode
	if err := s.db.WithContext(ctx).
		Where("shop_id = ? AND deleted_at IS NULL", shopID).Limit(1).Find(&rows).Error; err != nil {
		return domain.QRCode{}, false, err
	}
	if len(rows) == 0 {
		return domain.QRCode{}, false, nil
	}
	return rows[0], true, nil
}

type lookupRow struct {
	ShopID    string
	ShopName  string
	TargetURL string
	IsActive  bool
	ExpiresAt *time.Time
}

// Lookup resolves a scanned short code to its shop in a single query.
func (s *Store) Lookup(ctx context.Context, code string) (Resolved, error) {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 16 {
		return Resolved{}, ErrNotFound
	}
	var rows []lookupRow
	if err := s.db.WithContext(ctx).Raw(
		`SELECT q.shop_id AS shop_id, COALESCE(s.shop_name,'') AS shop_name,
		        q.target_url AS target_url, q.is_active AS is_active, q.expires_at AS expires_at
		   FROM qr_codes q JOIN shop_details s ON s.id = q.shop_id
		  WHERE q.short_code = ? AND q.shop_id IS NOT NULL AND q.deleted_at IS NULL
		  LIMIT 1`, code,
	).Scan(&rows).Error; err != nil {
		return Resolved{}, err
	}
	if len(rows) == 0 {
		return Resolved{}, ErrNotFound
	}
	r := rows[0]
	if !r.IsActive || (r.ExpiresAt != nil && time.Now().After(*r.ExpiresAt)) {
		return Resolved{}, ErrNotFound
	}
	return Resolved{ShopID: r.ShopID, ShopName: r.ShopName, Slug: slugFromTarget(r.TargetURL)}, nil
}

// slugFromTarget extracts <slug> from ".../shop/<slug>/book" ("" otherwise).
func slugFromTarget(target string) string {
	i := strings.Index(target, "/shop/")
	if i < 0 {
		return ""
	}
	rest := strings.TrimSuffix(strings.TrimSpace(target[i+len("/shop/"):]), "/book")
	if rest == "" || strings.ContainsAny(rest, "/?#") {
		return ""
	}
	return rest
}
