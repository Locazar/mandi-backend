package http

import (
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"
	_ "github.com/rohit221990/mandi-backend/cmd/api/docs"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	handlerInterface "github.com/rohit221990/mandi-backend/pkg/api/handler/interfaces"
	mw "github.com/rohit221990/mandi-backend/pkg/api/middleware"
	"github.com/rohit221990/mandi-backend/pkg/api/routes"
	applogger "github.com/rohit221990/mandi-backend/pkg/logger"
	"github.com/rohit221990/mandi-backend/pkg/service/presence"
	"github.com/rohit221990/mandi-backend/pkg/utils"
	swaggerfiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

type ServerHTTP struct {
	Engine *gin.Engine
}

// @title						Mandi-backend API
// @description				Backend API built with Golang using Clean Code architecture. \nGithub: [https://github.com/rohit221990/mandi-backend].
//
// @contact.name				For API Support
// @contact.email				rohit.jangid.social@gmail.com
//
// @license.name				MIT
// @license.url				https://opensource.org/licenses/MIT
//
// @BasePath					/api
// @SecurityDefinitions.apikey	BearerAuth
// @Name						Authorization
// @In							headerNewServerHTTP
// @Description				Add prefix of Bearer before  token Ex: "Bearer token"
// @Query.collection.format	multi
func NewServerHTTP(authHandler handlerInterface.AuthHandler, middleware mw.Middleware,
	adminHandler handlerInterface.AdminHandler, userHandler handlerInterface.UserHandler,
	cartHandler handlerInterface.CartHandler, paymentHandler handlerInterface.PaymentHandler,
	productHandler handlerInterface.ProductHandler, orderHandler handlerInterface.OrderHandler,
	couponHandler handlerInterface.CouponHandler, offerHandler handlerInterface.OfferHandler,
	stockHandler handlerInterface.StockHandler, branHandler handlerInterface.BrandHandler,
	notificationHandler handlerInterface.NotificationHandler, promotionHandler handlerInterface.PromotionHandler,
	fcmTokenHandler handlerInterface.FcmTokenHandler,
	searchHandler handlerInterface.SearchHandler,
	alertHandler handlerInterface.AlertHandler,
	uiHandler handlerInterface.UIHandler,
	alertTemplateHandler handlerInterface.AlertTemplateHandler,
	bannerUserHandler handlerInterface.BannerUserHandler,
	subscriptionPaymentHandler handlerInterface.SubscriptionPaymentHandler,
	subscriptionHandler handlerInterface.SubscriptionHandler,
	sellerGuideHandler handlerInterface.SellerGuideHandler,
	jobHandler *handler.JobHandler,
	jobCategoryHandler *handler.JobCategoryHandler,
	platformUserHandler handlerInterface.PlatformUserHandler,
	mobileAuthHandler handlerInterface.OTPAuthRequestHandler,
	aiHandler *handler.AIHandler,
	invoiceHandler handlerInterface.InvoiceHandler,
	shopUpdateHandler *handler.ShopUpdateHandler,
	languageHandler *handler.LanguageHandler,
	qrCodeHandler *handler.QRCodeHandler,
	onboardingNudgeHandler *handler.OnboardingNudgeHandler,
	customerNudgeHandler *handler.CustomerNudgeHandler,
	rewardHandler *handler.RewardHandler,
	verificationNotificationHandler *handler.VerificationNotificationHandler,
	appUpdateConfigHandler *handler.AppUpdateConfigHandler,
	districtNudgeHandler *handler.DistrictNudgeHandler,
	subscriptionExpiryNudgeHandler *handler.SubscriptionExpiryNudgeHandler,
	subscriptionExpiredNudgeHandler *handler.SubscriptionExpiredNudgeHandler,
	dealHandler *handler.DealHandler,
	notifyCustomerRequestHandler *handler.NotifyCustomerRequestHandler,
	shopProductEnquiryHandler *handler.ShopProductEnquiryHandler,
	waRelayHandler *handler.WARelayHandler,
	leadRequestHandler *handler.LeadRequestHandler,
	shopActionLogHandler *handler.ShopActionLogHandler,
	customerWAHandler *handler.CustomerWAHandler,
	callRequestHandler *handler.CallRequestHandler,
	posterNudgeAdminHandler *handler.PosterNudgeAdminHandler,
	bookingPublicHandler *handler.BookingPublicHandler,
	bookingSellerHandler *handler.BookingSellerHandler,
	bookingPlatformAdminHandler *handler.BookingPlatformAdminHandler,
	enquiryModeAdminHandler *handler.EnquiryModeAdminHandler,
	tableBookingHandler *handler.TableBookingHandler,
	walkInCheckinHandler *handler.WalkInCheckinHandler,
	walkInStaffHandler *handler.WalkInStaffHandler,
	serviceTypeHandler *handler.ServiceTypeHandler,
) *ServerHTTP {

	engine := gin.New()

	engine.RedirectTrailingSlash = true

	engine.LoadHTMLGlob("views/*.html")

	engine.Use(applogger.RequestLogger())
	engine.Use(utils.RecoveryMiddleware())
	engine.Use(mw.CORSMiddleware())
	// Stamps last_seen_at for whichever account the route's auth middleware
	// resolved, so retention can be measured without any app change. Must be
	// registered here, before the route groups below: gin bakes each route's
	// handler chain at registration time, so an Engine.Use() afterwards would
	// silently never run. No-op until presence.Init is called in main.
	engine.Use(presence.Middleware())
	engine.MaxMultipartMemory = 500 << 20 // 500 MB max for video uploads

	// swagger docs
	engine.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerfiles.Handler))

	// Handle icon requests with fallback
	engine.GET("/uploads/icon/*filepath", func(c *gin.Context) {
		fileParam := c.Param("filepath")
		fullPath, err := filepath.Abs("./uploads/icon" + fileParam)
		if err != nil {
			c.Status(404)
			return
		}

		if _, err := os.Stat(fullPath); os.IsNotExist(err) {
			defaultIconPath, err := filepath.Abs("./uploads/icon/default.svg")
			if err != nil {
				c.Status(404)
				return
			}
			if _, err := os.Stat(defaultIconPath); os.IsNotExist(err) {
				c.Status(404)
				return
			}
			c.File(defaultIconPath)
			return
		}

		c.File(fullPath)
	})

	file, err := os.OpenFile("server.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		log.Fatal("Failed to open log file:", err)
	}

	// Send logs to file
	log.SetOutput(file)

	// Offers still write to local disk; keep until that namespace is migrated.
	engine.StaticFS("/uploads/offers", http.Dir("./uploads/offers"))
	// Bundled assets — not user uploads.
	engine.StaticFS("/uploads/promotions", http.Dir("./uploads/promotions"))
	// Locazar brand icon used as the default image in push notifications.
	engine.StaticFile("/uploads/locazar_app.jpg", "./uploads/locazar_app.jpg")

	// Admin portal pages (no auth on the HTML itself; JS sends Bearer token)
	engine.GET("/admin/videos", func(c *gin.Context) {
		c.HTML(http.StatusOK, "admin-videos.html", nil)
	})

	// set up routes
	routes.UserRoutes(engine.Group("/api"), authHandler, middleware, userHandler, cartHandler,
		productHandler, paymentHandler, orderHandler, couponHandler, offerHandler, stockHandler, branHandler, notificationHandler, promotionHandler, subscriptionPaymentHandler, subscriptionHandler, searchHandler, invoiceHandler)
	routes.DealRoutes(engine.Group("/api"), dealHandler)
	routes.UserBannerRoutes(engine.Group("/api"), bannerUserHandler)
	routes.ShopUpdateRoutes(engine.Group("/api"), middleware, adminHandler, shopUpdateHandler)
	// QR redirects: public /r/:code on the root engine + admin CRUD under /api.
	routes.QRCodeRoutes(engine, engine.Group("/api"), middleware, adminHandler, qrCodeHandler)
	routes.RewardRoutes(engine.Group("/api"), middleware, adminHandler, rewardHandler)
	routes.LanguageRoutes(engine.Group("/api"), middleware, languageHandler)
	routes.SellerGuideRoutes(engine.Group("/api"), sellerGuideHandler)
	routes.SellerRoutes(engine.Group("/api"), middleware, jobHandler)
	routes.AdminRoutes(engine.Group("/api/admin"), authHandler, middleware, adminHandler,
		productHandler, paymentHandler, orderHandler, couponHandler, offerHandler, stockHandler, branHandler, promotionHandler, fcmTokenHandler, notificationHandler, alertHandler, uiHandler, alertTemplateHandler,
		jobHandler, jobCategoryHandler, platformUserHandler, mobileAuthHandler, sellerGuideHandler, invoiceHandler, onboardingNudgeHandler, customerNudgeHandler, verificationNotificationHandler, appUpdateConfigHandler, districtNudgeHandler, subscriptionExpiryNudgeHandler, subscriptionExpiredNudgeHandler, notifyCustomerRequestHandler, shopProductEnquiryHandler, waRelayHandler, leadRequestHandler, shopActionLogHandler, customerWAHandler, posterNudgeAdminHandler)
	routes.UIRoutes(engine.Group("/api/web"), middleware, uiHandler)

	// Booking & appointment system (additive, isolated — BOOKING_PLAN.md).
	routes.BookingRoutes(engine.Group("/api"), middleware, bookingPublicHandler, bookingSellerHandler)
	// Admin-portal-only booking config (shared default cancel reasons) — its own
	// authenticated group since it's a separate gin.Group instance from the one
	// AdminRoutes uses above.
	routes.BookingPlatformAdminRoutes(engine.Group("/api/admin", middleware.AuthenticateAdmin()), adminHandler, bookingPlatformAdminHandler)
	// Restaurant table booking (additive; admin-enabled per shop).
	routes.TableBookingRoutes(engine.Group("/api"), middleware, tableBookingHandler)
	routes.WalkInCheckinRoutes(engine.Group("/api"), middleware, walkInCheckinHandler, walkInStaffHandler)
	routes.ServiceTypeRoutes(engine.Group("/api"), middleware, serviceTypeHandler)
	routes.SubCategoryAttributeRoutes(engine.Group("/api"), middleware)
	routes.TableBookingAdminRoutes(engine.Group("/api/admin", middleware.AuthenticateAdmin()), adminHandler, tableBookingHandler)
	routes.ShopFeatureAdminRoutes(engine.Group("/api/admin", middleware.AuthenticateAdmin()), adminHandler, handler.NewShopFeaturesHandler())
	routes.EnquiryModeAdminRoutes(engine.Group("/api/admin", middleware.AuthenticateAdmin()), adminHandler, enquiryModeAdminHandler)

	// Public shop-product enquiry — no auth (website visitors submit from shop profile pages)
	engine.POST("/api/public/shop-product-enquiries", shopProductEnquiryHandler.Submit)

	// Public lead requests — no auth (SEO landing page captures customer interest)
	engine.POST("/api/public/lead-requests", leadRequestHandler.Submit)

	// Public shop interaction log — no auth (customer web app fires these on directions/call/whatsapp/copy)
	engine.POST("/api/public/shop/action-log", shopActionLogHandler.Record)

	// Public call requests — the web app sends the customer's token from its OTP
	// step; without a matching one the seller gets no WhatsApp message.
	engine.POST("/api/public/call-requests", callRequestHandler.Submit)
	engine.GET("/api/admin/call-requests", middleware.AuthenticateAdmin(), adminHandler.RequireStaff(), callRequestHandler.List)

	// WhatsApp Business webhook — Meta sends GET for verification and POST for messages.
	// No auth: Meta verifies using the hub.verify_token challenge.
	engine.GET("/api/webhook/whatsapp", waRelayHandler.VerifyWebhook)
	engine.POST("/api/webhook/whatsapp", waRelayHandler.ReceiveWebhook)
	routes.AIRoutes(engine.Group("/api"), aiHandler)

	// Public advertisement endpoints — no auth required (used by mobile app)
	engine.GET("/api/advertisements/active", adminHandler.GetActiveAdvertisements)
	engine.GET("/api/advertisements/active/filter", adminHandler.GetActiveAdvertisementsFiltered)

	// Feature flags object — read by mobile apps on launch to gate features
	engine.GET("/api/feature-flags", adminHandler.GetFeatureFlagsObject)
	// App configs — read by clients without admin auth
	engine.GET("/api/app-configs", adminHandler.ListAppConfigs)
	engine.GET("/api/app-configs/:config_key", adminHandler.GetAppConfigByKey)
	// Structured global config (CDN, feature flags, HTTP, image upload) — read by
	// mobile apps on launch (RemoteConfigService). Same data as /api/admin/config;
	// this route just skips the admin-auth requirement for client reads.
	engine.GET("/api/app-config", adminHandler.GetGlobalConfig)
	// Seller onboarding wizard text/copy — read by the seller-app without admin auth.
	// Same data as /api/admin/onboarding-copy; this route just skips the admin-auth requirement.
	engine.GET("/api/onboarding-copy", adminHandler.GetOnboardingCopy)
	// Help center (support contact details + FAQs) — read by clients without admin auth
	engine.GET("/api/help", adminHandler.GetHelpCenter)

	// PIN code lookup (city/district/state) — used by admin-portal's shop
	// address verification screen; no admin dependencies, so constructed
	// directly here rather than threaded through wire.
	pincodeHandler := handler.NewPincodeHandler()
	engine.GET("/api/pincode/:pincode", pincodeHandler.GetPincodeDetails)

	// log registered routes for debug
	for _, route := range engine.Routes() {
		log.Printf("GIN route registered: %s %s -> %s", route.Method, route.Path, route.Handler)
	}

	// no handler
	engine.NoRoute(func(ctx *gin.Context) {
		ctx.JSON(http.StatusNotFound, gin.H{
			"message": "invalid url go to /swagger/index.html for api documentation",
		})
	})

	return &ServerHTTP{Engine: engine}
}

func (s *ServerHTTP) Start() error {
	return http.ListenAndServe(":3000", alwaysCORS(s.Engine))
}

// alwaysCORS sets CORS headers on every response and short-circuits OPTIONS
// preflights outside of Gin's router entirely — before Gin (and its
// RedirectTrailingSlash) ever sees the request.
//
// Why this is needed: some registered routes end in a trailing slash (e.g.
// department.POST("/", ...) -> "/departments/") and some don't (e.g.
// attrOption.DELETE("/:option_id", ...) -> ".../options/:option_id"). Any
// request whose path trailing-slash doesn't match its route's registration
// makes Gin's RedirectTrailingSlash issue an internal 301/307 redirect
// *before* engine.Use() middleware — including CORSMiddleware — runs on
// that request, so the redirect response carries no CORS headers and the
// browser reports a CORS failure on the preflight instead of following a
// redirect. Setting headers here, before Gin's router runs at all, means
// they're present on every response Gin produces (including a redirect),
// and preflights never depend on routing/redirect behavior succeeding.
func alwaysCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Origin, Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
