package tablebooking

import (
	"context"

	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxReviewChars = 1000
	MaxReplyChars  = 500
	// A guest can review for this long after their table.
	ReviewWindowDays = 30
)

// Review is one guest review. CustomerName is shortened ("Asha K.") before it
// leaves the server.
type Review struct {
	ID           int64      `json:"id"`
	BookingID    int64      `json:"booking_id"`
	CustomerName string     `json:"customer_name"`
	Rating       int        `json:"rating"`
	Comment      string     `json:"comment"`
	Reply        string     `json:"reply"`
	RepliedAt    *time.Time `json:"replied_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// ReviewSummary is the public rating line for a restaurant.
type ReviewSummary struct {
	Average   float64     `json:"average"`
	Count     int         `json:"count"`
	Breakdown map[int]int `json:"breakdown"` // stars → count
}

// shortName turns "Asha Kumar Singh" into "Asha S." so a public review never
// shows a full name.
func shortName(full string) string {
	parts := strings.Fields(full)
	switch len(parts) {
	case 0:
		return "Guest"
	case 1:
		return parts[0]
	}
	last, _ := utf8.DecodeRuneInString(parts[len(parts)-1])
	return parts[0] + " " + strings.ToUpper(string(last)) + "."
}

// CreateReview records the customer's review of a completed booking. One per
// booking, within ReviewWindowDays of the table.
func (s *Service) CreateReview(ctx context.Context, bookingID int64, customerID string, rating int, comment string) (*Review, error) {
	comment = strings.TrimSpace(comment)
	if rating < 1 || rating > 5 {
		return nil, newErr(CodeInvalidInput, "Please choose a rating from 1 to 5 stars")
	}
	if utf8.RuneCountInString(comment) > MaxReviewChars {
		return nil, errf(CodeInvalidInput, "Please keep your review under %d characters", MaxReviewChars)
	}
	b, err := s.loadBooking(s.db.WithContext(ctx), bookingID)
	if err != nil {
		return nil, err
	}
	if customerID == "" || b.CustomerID != customerID {
		return nil, newErr(CodeNotFound, "Booking not found")
	}
	if !s.feature(ctx, b.ShopID, shopfeatures.TableReviews) {
		return nil, newErr(CodeFeatureDisabled, "This restaurant is not taking reviews")
	}
	if b.Status != StatusCompleted {
		return nil, newErr(CodeInvalidTransition, "You can review a table after your visit")
	}
	if s.now().After(b.StartsAt.AddDate(0, 0, ReviewWindowDays)) {
		return nil, newErr(CodeConflict, "The time to review this visit has passed")
	}
	var r Review
	res := s.db.WithContext(ctx).Raw(`
		INSERT INTO table_booking_reviews (booking_id, shop_id, customer_id, customer_name, rating, comment)
		VALUES (?,?,?,?,?,?)
		ON CONFLICT (booking_id) DO NOTHING
		RETURNING id, booking_id, customer_name, rating, comment, reply, replied_at, created_at`,
		bookingID, b.ShopID, customerID, shortName(b.CustomerName), rating, comment).Scan(&r)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, newErr(CodeConflict, "You have already reviewed this visit")
	}
	return &r, nil
}

// ShopReviews is the public list plus the rating summary, newest first.
func (s *Service) ShopReviews(ctx context.Context, shopID string, limit, offset int) (ReviewSummary, []Review, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	sum := ReviewSummary{Breakdown: map[int]int{1: 0, 2: 0, 3: 0, 4: 0, 5: 0}}
	if !s.feature(ctx, shopID, shopfeatures.TableReviews) {
		return sum, []Review{}, nil // not part of this restaurant's plan: nothing to show
	}
	var counts []struct {
		Rating int
		N      int
	}
	if err := s.db.WithContext(ctx).Raw(
		`SELECT rating, COUNT(*) AS n FROM table_booking_reviews WHERE shop_id = ? GROUP BY rating`, shopID).Scan(&counts).Error; err != nil {
		return sum, nil, err
	}
	total := 0
	for _, c := range counts {
		sum.Breakdown[c.Rating] = c.N
		sum.Count += c.N
		total += c.Rating * c.N
	}
	if sum.Count > 0 {
		sum.Average = float64(int(float64(total)/float64(sum.Count)*10+0.5)) / 10
	}
	list := []Review{}
	err := s.db.WithContext(ctx).Raw(`
		SELECT id, booking_id, customer_name, rating, comment, reply, replied_at, created_at
		FROM table_booking_reviews WHERE shop_id = ? ORDER BY id DESC LIMIT ? OFFSET ?`,
		shopID, limit, offset).Scan(&list).Error
	return sum, list, err
}

// ReplyToReview sets the restaurant's reply to a review of its own shop.
func (s *Service) ReplyToReview(ctx context.Context, reviewID int64, shopID, reply string) (*Review, error) {
	if err := s.requireFeature(ctx, shopID, shopfeatures.TableReviews, "Guest reviews"); err != nil {
		return nil, err
	}
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return nil, newErr(CodeInvalidInput, "Please write a reply")
	}
	if utf8.RuneCountInString(reply) > MaxReplyChars {
		return nil, errf(CodeInvalidInput, "Please keep your reply under %d characters", MaxReplyChars)
	}
	var r Review
	res := s.db.WithContext(ctx).Raw(`
		UPDATE table_booking_reviews SET reply = ?, replied_at = NOW()
		WHERE id = ? AND shop_id = ?
		RETURNING id, booking_id, customer_name, rating, comment, reply, replied_at, created_at`,
		reply, reviewID, shopID).Scan(&r)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, newErr(CodeNotFound, "Review not found")
	}
	return &r, nil
}

// reviewedSet marks which of the customer's bookings already have a review.
func (s *Service) reviewedSet(ctx context.Context, ids []int64) map[int64]bool {
	out := map[int64]bool{}
	if len(ids) == 0 {
		return out
	}
	var got []int64
	s.db.WithContext(ctx).Raw(`SELECT booking_id FROM table_booking_reviews WHERE booking_id IN ?`, ids).Scan(&got)
	for _, id := range got {
		out[id] = true
	}
	return out
}

// ReviewsEnabled reports whether the restaurant takes guest reviews.
func (s *Service) ReviewsEnabled(ctx context.Context, shopID string) bool {
	return s.feature(ctx, shopID, shopfeatures.TableReviews)
}

// Features returns which sellable features the shop has, for its own app.
func (s *Service) Features(ctx context.Context, shopID string) map[string]bool {
	out := map[string]bool{}
	for _, f := range shopfeatures.Catalog {
		out[f.Key] = s.feature(ctx, shopID, f.Key)
	}
	return out
}
