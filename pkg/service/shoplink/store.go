// Package shoplink gives a seller the public link to share for their shop.
// The link an admin set for the shop in admin-portal (Shops → WhatsApp Link,
// column whatsapp_share_link) wins; otherwise it is the shop's name-based
// address (https://locazar.in/shop/<name-city>), the same one
// customer-web-app derives, so a shared link never shows the internal id.
package shoplink

import (
	"context"
	"errors"
	"strings"

	"github.com/rohit221990/mandi-backend/pkg/utils"
	"gorm.io/gorm"
)

// ErrNoShop: the shop id matched nothing.
var ErrNoShop = errors.New("shop not found")

// Link is what the seller app puts on the share card.
type Link struct {
	URL        string `json:"url"`
	BookingURL string `json:"booking_url"`
	Slug       string `json:"slug"`
	// ByName is false when the id link had to be used: the name gives no
	// usable address, or another listed shop already has the same one.
	ByName bool `json:"by_name"`
	// AdminSet is true when URL is the link set in admin-portal.
	AdminSet bool `json:"admin_set"`
}

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db: db} }

type shopRow struct {
	ID       string
	Name     string
	City     string
	ShareURL string // whatsapp_share_link, set in admin-portal
}

// ForShop builds the share link for one shop.
//
// The website resolves a name-based address against its list of active shops
// (GET /api/public/shops) and opens the FIRST match. If another active shop
// produces the same address, a name link could open the wrong shop, so the
// id link — which always opens the right one, and which the website
// redirects to the shop's own address — is returned instead.
func (s *Store) ForShop(ctx context.Context, shopID string) (Link, error) {
	var self []shopRow
	if err := s.db.WithContext(ctx).Raw(
		`SELECT id, COALESCE(shop_name,'') AS name, COALESCE(city,'') AS city,
		        COALESCE(whatsapp_share_link,'') AS share_url
		   FROM shop_details WHERE id = ?`, shopID,
	).Scan(&self).Error; err != nil {
		return Link{}, err
	}
	if len(self) == 0 {
		return Link{}, ErrNoShop
	}

	// Same set the website's resolver searches (PublicListShops: active shops).
	var others []shopRow
	if err := s.db.WithContext(ctx).Raw(
		`SELECT id, COALESCE(shop_name,'') AS name, COALESCE(city,'') AS city
		   FROM shop_details WHERE shop_status = 'active' AND id <> ?`, shopID,
	).Scan(&others).Error; err != nil {
		return Link{}, err
	}
	return pick(self[0], others), nil
}

// pick is the decision, kept pure for tests. The admin-set link replaces the
// shop URL; the booking link stays on the shop's own page, since "/book"
// can't safely be appended to an arbitrary admin-entered link.
func pick(self shopRow, others []shopRow) Link {
	link := pickByName(self, others)
	if u := AdminLink(self.ShareURL); u != "" {
		link.URL = u
		link.AdminSet = true
	}
	return link
}

// AdminLink cleans the link an admin typed: blank or unusable values give "",
// a missing scheme or plain http becomes https (shares must be secure links).
func AdminLink(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" || strings.ContainsAny(u, " \t\n") {
		return ""
	}
	lower := strings.ToLower(u)
	switch {
	case strings.HasPrefix(lower, "https://"):
	case strings.HasPrefix(lower, "http://"):
		u = "https://" + u[len("http://"):]
	case strings.Contains(lower, "://"):
		return "" // some other scheme: not a web link
	default:
		// No scheme: the part before the first "/" must be a plain host, so
		// values like "javascript:x.com" are refused.
		if host, _, _ := strings.Cut(u, "/"); strings.Contains(host, ":") {
			return ""
		}
		u = "https://" + u
	}
	if len(u) <= len("https://") || !strings.Contains(u[len("https://"):], ".") {
		return ""
	}
	return strings.TrimRight(u, "/")
}

func pickByName(self shopRow, others []shopRow) Link {
	idLink := func() Link {
		u := utils.ShopSiteOrigin + "/shop/" + self.ID
		return Link{URL: u, BookingURL: u + "/book", Slug: self.ID, ByName: false}
	}
	name := strings.TrimSpace(self.Name)
	if name == "" {
		return idLink()
	}
	slug := utils.ShopSlug(name, self.City)
	if slug == "" {
		return idLink()
	}
	for _, o := range others {
		if utils.ShopSlug(strings.TrimSpace(o.Name), o.City) == slug {
			return idLink()
		}
	}
	u := utils.ShopSiteOrigin + "/shop/" + slug
	return Link{URL: u, BookingURL: u + "/book", Slug: slug, ByName: true}
}
