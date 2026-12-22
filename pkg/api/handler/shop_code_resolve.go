package handler

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingqr"
)

// shopCodeLookup maps a QR short code to its shop (bookingqr.Store).
type shopCodeLookup interface {
	Lookup(ctx context.Context, code string) (bookingqr.Resolved, error)
}

var shopCodeResolver shopCodeLookup

// SetShopCodeResolver enables short-code support on the user shop endpoints.
func SetShopCodeResolver(r shopCodeLookup) { shopCodeResolver = r }

// resolveShopRef returns the shop id for a path value that is either a real
// shop id (returned unchanged) or a QR short code (https://locazar.com/r/<code>).
// Customer-app builds that predate the short-link scanner put the scanned code
// straight into GET /api/shop/:id, so the backend maps it. Any miss returns the
// input as it was, so behaviour for ids is exactly what it was before.
func resolveShopRef(ctx *gin.Context, ref string) string {
	ref = strings.TrimSpace(ref)
	if shopCodeResolver == nil || ref == "" || len(ref) > 16 || strings.HasPrefix(ref, "shp_") {
		return ref
	}
	r, err := shopCodeResolver.Lookup(ctx.Request.Context(), ref)
	if err != nil || r.ShopID == "" {
		return ref
	}
	return r.ShopID
}

// ShopRefParam is route middleware: it swaps a QR short code in the :shop_id
// path value for the real shop id before the handler runs, so every shop
// endpoint (products, follow, rating, review, like, feedback) accepts what an
// older customer app took from the scanner. Real ids pass through untouched.
func ShopRefParam() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		for i := range ctx.Params {
			if ctx.Params[i].Key == "shop_id" {
				ctx.Params[i].Value = resolveShopRef(ctx, ctx.Params[i].Value)
			}
		}
		ctx.Next()
	}
}
