package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	handlerInterface "github.com/rohit221990/mandi-backend/pkg/api/handler/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
	"github.com/rohit221990/mandi-backend/pkg/domain"
)

// BookingRoutes registers the booking & appointment API.
//
//   - publicAPI  = engine.Group("/api")        — customer endpoints (optional auth)
//   - rootEngine = the bare engine             — public-by-code status endpoints
//
// The booking system is additive and isolated; nothing here alters existing
// routes. All operational rules come from the config system (BOOKING_PLAN.md §1).
func BookingRoutes(
	api *gin.RouterGroup,
	mw middleware.Middleware,
	publicH *handler.BookingPublicHandler,
	sellerH *handler.BookingSellerHandler,
) {
	// ── Customer / public ────────────────────────────────────────────────
	// Everything lives under a dedicated /api/booking namespace so it can never
	// collide with the existing /api/shops/:admin_id group (gin forbids two
	// different param names on the same path segment).
	bk := api.Group("/booking")
	{
		bk.GET("/shops/:shop_id/config", handler.ShopRefParam(), publicH.GetShopBookingConfig)
		bk.GET("/shops/:shop_id/services", handler.ShopRefParam(), publicH.ListShopServices)
		bk.GET("/shops/:shop_id/staff", handler.ShopRefParam(), publicH.ListShopStaff)
		bk.GET("/shops/:shop_id/availability", handler.ShopRefParam(), publicH.GetAvailability)

		// Batch: which services across these shops are bookable right now
		// (seller enabled the service + booking is on). Powers home "Book".
		bk.GET("/bookable", publicH.ListBookable)

		// Create endpoints accept an optional customer token (AuthenticateUser
		// also admits admins); customer_id is read from context when present.
		bk.POST("/create", mw.AuthenticateUser(), publicH.CreateBooking)
		bk.POST("/token", mw.AuthenticateUser(), publicH.CreateToken)

		// Link the signed-in customer's browser push token to their account so
		// booking confirm/decline notifications reach the website.
		bk.POST("/push/register", mw.AuthenticateUser(), publicH.RegisterWebPush)

		// Booking requests for a service's booking type ("Carpentry: Whole
		// house furniture work"). Sending one needs a signed-in customer (a
		// guest session is refused inside the handler).
		bk.GET("/shops/:shop_id/request-types", handler.ShopRefParam(), publicH.ListShopRequestTypes)
		// Batch: which services across these shops take bulk order requests.
		bk.GET("/bulk", publicH.ListBulkServices)
		bk.POST("/service-requests", mw.AuthenticateUser(), publicH.CreateServiceRequest)
		bk.GET("/service-requests/mine", mw.AuthenticateUser(), publicH.ListMyServiceRequests)
		bk.POST("/service-requests/:id/cancel", mw.AuthenticateUser(), publicH.CancelMyServiceRequest)

		// Public status page by code — no auth (unguessable base62 code).
		pub := bk.Group("/public/b")
		{
			pub.GET("/:code", publicH.GetStatus)
			pub.POST("/:code/cancel", publicH.CancelByCode)
			pub.POST("/:code/checkin", publicH.CheckinByCode)
			pub.POST("/:code/running-late", publicH.ReportRunningLate)
			pub.POST("/:code/reschedule", publicH.RescheduleByCode)
			pub.POST("/:code/proposal/accept", publicH.AcceptProposal)
			pub.POST("/:code/proposal/decline", publicH.DeclineProposal)
			// Customer feedback after a completed visit (one per booking).
			pub.GET("/:code/feedback", publicH.GetFeedback)
			pub.POST("/:code/feedback", publicH.SubmitFeedback)
		}

		// Public, token-gated .ics subscription feed — "share the calendar with
		// anyone" (any calendar app subscribes by URL; see booking_calendar_feed.go).
		bk.GET("/public/calendar/:shop_id", publicH.GetCalendarFeed)

		// Customer-app scanner: resolve a scanned appointment-QR code to its shop.
		bk.GET("/public/qr/:code", publicH.ResolveBookingQR)
	}

	// ── Seller ───────────────────────────────────────────────────────────
	// The shop's public share link (name-based, no internal id) for the
	// seller app's "Share my shop" card. Own prefix, so it cannot collide.
	sellerShop := api.Group("/seller/shop", mw.AuthenticateAdmin())
	sellerShop.GET("/share-link", sellerH.ShopShareLink)
	// Mapped QR codes (shop page, walk-in page, booking page): code -> shop id.
	sellerShop.GET("/qr", sellerH.GetShopQR)
	// The same QR drawn by the server as a PNG (short link only).
	sellerShop.GET("/qr/image", sellerH.GetShopQRImage)
	// The seller deletes their own account (store requirement).
	api.Group("/seller/account", mw.AuthenticateAdmin()).POST("/delete", sellerH.DeleteAccount)

	seller := api.Group("/seller/booking", mw.AuthenticateAdmin())
	{
		seller.GET("/access", sellerH.GetAccess)
		seller.GET("/qr", sellerH.GetBookingQR)
		seller.POST("/access-request", sellerH.RequestAccess)
		seller.GET("/types", sellerH.GetTypes)
		seller.PUT("/default-type", sellerH.SetDefaultType)
		seller.GET("/settings", sellerH.GetSettings)
		seller.PUT("/settings", sellerH.PutSettings)

		seller.GET("/subcategories", sellerH.ListSubCategories)
		seller.GET("/request-types", sellerH.ListRequestTypes)
		seller.PUT("/request-types/:sub_category_id", sellerH.PutRequestTypes)
		seller.POST("/request-types/:sub_category_id/options", sellerH.AddOwnRequestOption)
		seller.DELETE("/request-types/:sub_category_id/options/:type_id", sellerH.RemoveOwnRequestOption)
		seller.GET("/bulk-status", sellerH.BulkStatus)
		seller.GET("/bulk/:sub_category_id", sellerH.GetBulk)
		seller.PUT("/bulk/:sub_category_id", sellerH.PutBulk)
		// Customers' booking requests: list, accept, decline.
		seller.GET("/service-requests", sellerH.ListServiceRequests)
		seller.POST("/service-requests/:id/accept", sellerH.AcceptServiceRequest)
		seller.POST("/service-requests/:id/decline", sellerH.DeclineServiceRequest)
		seller.GET("/services", sellerH.ListServices)
		seller.POST("/services", sellerH.EnableService)
		seller.GET("/services/:id/photos", sellerH.ListServicePhotos)
		seller.POST("/services/:id/photos", sellerH.AddServicePhoto)
		seller.DELETE("/services/:id/photos/:photo_id", sellerH.DeleteServicePhoto)

		seller.GET("/resources", sellerH.ListResources)
		seller.POST("/resources", sellerH.UpsertResource)

		seller.POST("/availability", sellerH.SetAvailabilityRule)

		seller.GET("/bookings", sellerH.ListBookings)
		seller.GET("/bookings/range", sellerH.ListBookingsRange)
		seller.POST("/bookings", sellerH.CreateWalkIn)
		seller.POST("/bookings/:id/:action", sellerH.BookingAction)

		// Service desk. Separate prefixes so nothing can collide with
		// /bookings/:id/:action above.
		seller.POST("/walk-ins", sellerH.StartWalkIn)
		seller.POST("/assignments/:id", sellerH.AssignResource)
		seller.GET("/visits/:id", sellerH.GetVisit)
		seller.PUT("/visits/:id", sellerH.SaveVisit)
		seller.GET("/history/:id", sellerH.GetCustomerHistory)
		// Offer a customer another time; how reliably requests get answered.
		seller.POST("/proposals/:id", sellerH.ProposeTime)
		seller.GET("/response-score", sellerH.GetResponseScore)
		// Arrival handling: late customer choices, "running late" answers,
		// undoing a no-show, holding off the no-show prompt.
		seller.GET("/late-options/:id", sellerH.GetLateOptions)
		seller.POST("/late-actions/:id", sellerH.ApplyLateAction)
		seller.POST("/late-decisions/:id", sellerH.DecideRunningLate)
		seller.POST("/no-show-undos/:id", sellerH.UndoNoShow)
		seller.POST("/arrival-waits/:id", sellerH.WaitMore)

		// Blocked time (supplier visit, lunch, …): nothing can be booked inside.
		seller.GET("/blocks", sellerH.ListBlocks)
		seller.POST("/blocks", sellerH.CreateBlock)
		seller.DELETE("/blocks/:id", sellerH.DeleteBlock)

		seller.GET("/calendar-feed-url", sellerH.GetCalendarFeedURL)
	}
}

// BookingPlatformAdminRoutes registers the admin-portal-only booking config
// surface (today: the shared default cancel reasons) under /api/admin, gated
// by the canManageSettings permission — distinct from a seller's own shop
// settings, which live under /api/seller/booking above.
func BookingPlatformAdminRoutes(
	api *gin.RouterGroup,
	adminHandler handlerInterface.AdminHandler,
	h *handler.BookingPlatformAdminHandler,
) {
	grp := api.Group("/booking", adminHandler.RequirePermission(domain.PermCanManageSettings))
	{
		grp.GET("/cancel-reasons", h.GetCancelReasons)
		grp.PUT("/cancel-reasons", h.PutCancelReasons)
		// Which shops have appointment booking switched on.
		grp.GET("/shops", h.ListShops)
		grp.PUT("/shops/:shop_id/access", h.SetShopAccess)
		// The appointment types (Salon, Restaurant, …) each shop gets.
		grp.GET("/types", h.ListTypes)
		grp.PUT("/shops/:shop_id/types", h.SetShopTypes)
		// Sellers asking to have booking switched on.
		grp.GET("/access-requests", h.ListAccessRequests)
		grp.PUT("/access-requests/:id", h.DecideAccessRequest)
		// Booking types per Services sub-category, and request settings.
		grp.GET("/request-type-services", h.ListRequestTypeServices)
		grp.GET("/request-types", h.ListAdminRequestTypes)
		grp.POST("/request-types", h.CreateAdminRequestType)
		grp.PUT("/request-types/:id", h.UpdateAdminRequestType)
		grp.PUT("/request-type-order", h.ReorderAdminRequestTypes)
		grp.GET("/service-request-settings", h.GetServiceRequestSettings)
		grp.PUT("/service-request-settings", h.PutServiceRequestSettings)
		// Read-only: a shop's appointments and booking requests.
		grp.GET("/shops/:shop_id/bookings", h.ListShopBookingsAdmin)
	}
}
