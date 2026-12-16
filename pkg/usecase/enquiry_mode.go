package usecase

import (
	"context"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/service/enquirymode"
	"gorm.io/gorm"
)

// withEnquiryMode stamps each item with how a customer may enquire about it.
// It never fails: with no resolver, or if the flags cannot be read, every item
// is "negotiation" (today's behaviour).
func withEnquiryMode(ctx context.Context, r *enquirymode.Resolver, items []response.ProductItems) []response.ProductItems {
	for i := range items {
		items[i].EnquiryMode = r.ModeFor(ctx, items[i].DepartmentID, items[i].CategoryID, items[i].SubCategoryID)
	}
	return items
}

// newEnquiryResolver builds the resolver for a database, or nil (negotiation
// everywhere) when there is none.
func newEnquiryResolver(db *gorm.DB) *enquirymode.Resolver {
	if db == nil {
		return nil
	}
	return enquirymode.New(db)
}

// withPublicEnquiryMode is withEnquiryMode for the public (signed-out) product
// feed.
func withPublicEnquiryMode(ctx context.Context, r *enquirymode.Resolver, items []response.PublicProduct) []response.PublicProduct {
	for i := range items {
		items[i].EnquiryMode = r.ModeFor(ctx, items[i].DepartmentID, items[i].CategoryID, items[i].SubCategoryID)
	}
	return items
}
