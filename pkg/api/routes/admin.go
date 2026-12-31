package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	handlerInterface "github.com/rohit221990/mandi-backend/pkg/api/handler/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/subattrs"
)

func AdminRoutes(api *gin.RouterGroup, authHandler handlerInterface.AuthHandler, middleware middleware.Middleware,
	adminHandler handlerInterface.AdminHandler, productHandler handlerInterface.ProductHandler,
	paymentHandler handlerInterface.PaymentHandler, orderHandler handlerInterface.OrderHandler,
	couponHandler handlerInterface.CouponHandler, offerHandler handlerInterface.OfferHandler,
	stockHandler handlerInterface.StockHandler, branHandler handlerInterface.BrandHandler,
	promotionHandler handlerInterface.PromotionHandler, fcmTokenHandler handlerInterface.FcmTokenHandler,
	notificationHandler handlerInterface.NotificationHandler,
	alertHandler handlerInterface.AlertHandler, uiHandler handlerInterface.UIHandler,
	alertTemplateHandler handlerInterface.AlertTemplateHandler,
	jobHandler *handler.JobHandler, jobCategoryHandler *handler.JobCategoryHandler,
	platformUserHandler handlerInterface.PlatformUserHandler,
	mobileAuthHandler handlerInterface.OTPAuthRequestHandler,
	sellerGuideHandler handlerInterface.SellerGuideHandler,
	invoiceHandler handlerInterface.InvoiceHandler,
	onboardingNudgeHandler *handler.OnboardingNudgeHandler,
	customerNudgeHandler *handler.CustomerNudgeHandler,
	verificationNotificationHandler *handler.VerificationNotificationHandler,
	appUpdateConfigHandler *handler.AppUpdateConfigHandler,
	districtNudgeHandler *handler.DistrictNudgeHandler,
	subscriptionExpiryNudgeHandler *handler.SubscriptionExpiryNudgeHandler,
	subscriptionExpiredNudgeHandler *handler.SubscriptionExpiredNudgeHandler,
	notifyCustomerRequestHandler *handler.NotifyCustomerRequestHandler,
	shopProductEnquiryHandler *handler.ShopProductEnquiryHandler,
	waRelayHandler *handler.WARelayHandler,
	leadRequestHandler *handler.LeadRequestHandler,
	shopActionLogHandler *handler.ShopActionLogHandler,
	customerWAHandler *handler.CustomerWAHandler,
	posterNudgeAdminHandler *handler.PosterNudgeAdminHandler,
) {

	auth := api.Group("/auth")
	{
		login := auth.Group("/signin")
		{
			login.POST("/", authHandler.AdminLogin)
		}

		signup := auth.Group("/signup")
		{
			signup.POST("/", adminHandler.AdminSignUp)
			signup.POST("/verify", adminHandler.AdminSignUpVerify)
			signup.POST("/otp/send", adminHandler.SignupOtpSend)
			signup.POST("/otp/verify", adminHandler.AdminSignUpVerify)
		}

		auth.POST("/renew-access-token", authHandler.AdminRenewAccessToken())

		// Admin logout route
		auth.POST("/logout", authHandler.AdminLogout)
	}

	// Profile by phone: needs a login. Staff can look up any seller; a
	// seller only their own number (see the handler).
	api.GET("/profile", middleware.AuthenticateAdmin(), adminHandler.GetAdminWithShopVerificationByPhone)

	// Product details endpoint (public access)
	productDetails := api.Group("/product-details")
	{
		productDetails.GET("/details", adminHandler.GetAllProductDetails)
	}

	// Shop time management
	shop := api.Group("/shop")
	{
		// Opening/closing a shop needs the owner's (or staff) login. Reading
		// the hours stays open.
		shop.POST("/time/:shop_id", middleware.AuthenticateAdmin(), adminHandler.RequireOwner(domain.OwnedShop, handler.IDFromParam("shop_id")), adminHandler.SetShopTime)
		shop.GET("/time/:shop_id", adminHandler.GetShopTime)
	}

	// Web views for admin interface
	web := api.Group("/web")
	{
		web.POST("/ui", uiHandler.SellerUIEndpoint)
	}
	// {
	// 	web.GET("/login", func(c *gin.Context) {
	// 		c.HTML(200, "goauth.html", nil)
	// 	})
	// 	web.GET("/payment", func(c *gin.Context) {
	// 		c.HTML(200, "goauth.html", nil)
	// 	})
	// 	web.GET("/dashboard", func(c *gin.Context) {
	// 		c.HTML(200, "goauth.html", nil)
	// 	})
	// 	web.GET("/ui", func(c *gin.Context) {
	// 		c.HTML(200, "goauth.html", nil)
	// 	})
	// }

	// Registered before the admin-only middleware: AuthenticateUser accepts
	// both user and admin tokens, so sellers can also read advertisements.
	api.GET("/advertisements/", middleware.AuthenticateUser(), adminHandler.GetAllAdvertisements)

	// Seller-controlled store discount — FLAT/UPTO/Clearance badge on the shop
	// listing. Uses AuthenticateUser so seller tokens are accepted.
	storeDiscount := api.Group("/store-discount", middleware.AuthenticateUser())
	{
		storeDiscount.GET("", adminHandler.GetStoreDiscount)
		storeDiscount.PUT("", adminHandler.SetStoreDiscount)
		storeDiscount.DELETE("", adminHandler.RemoveStoreDiscount)
	}

	// Promotion–product assignment — seller applies one of their promotions to a product.
	productOffer := api.Group("/product-offer", middleware.AuthenticateUser())
	{
		productOffer.GET("", adminHandler.GetProductPromotion)
		productOffer.PUT("", adminHandler.ApplyOfferToProduct)
		productOffer.DELETE("", adminHandler.RemoveOfferFromProduct)
	}

	// Seller-facing alert routes: registered with AuthenticateUser (not
	// AuthenticateAdmin) so seller tokens can fetch/dismiss their own alerts
	// and read seller-facing flow/template content.
	sellerAlerts := api.Group("/alerts", middleware.AuthenticateUser())
	{
		sellerAlerts.GET("", alertHandler.GetSellerAlerts)
		sellerAlerts.GET("/", alertHandler.GetSellerAlerts)
		sellerAlerts.POST("/:key/dismiss", alertHandler.DismissAlert)
		// Records that the alert was displayed, which is what makes a template's
		// `frequency` (once/daily/weekly) take effect on the next fetch.
		sellerAlerts.POST("/:key/shown", alertHandler.MarkAlertShown)

		sellerFlows := sellerAlerts.Group("/flows")
		{
			sellerFlows.GET("", alertTemplateHandler.GetFlows)
			sellerFlows.GET("/:key", alertTemplateHandler.GetFlow)
			sellerFlows.POST("/:key/step/:step_number/complete", alertTemplateHandler.CompleteStep)
		}
		sellerAlerts.GET("/templates/:key", alertTemplateHandler.GetTemplateForSeller)
	}

	// Promotion categories and types are read-only for sellers — registered
	// with AuthenticateUser so seller tokens are accepted. The POST/DELETE
	// mutations stay inside the AuthenticateAdmin block below.
	sellerPromotions := api.Group("/promotions", middleware.AuthenticateUser())
	{
		sellerPromotions.GET("/categories/", promotionHandler.GetAllPromotionCategories)
		sellerPromotions.GET("/categories/:category_id", promotionHandler.GetPromotionCategoryByID)
		sellerPromotions.GET("/types/", promotionHandler.GetAllPromotionTypes)
		sellerPromotions.GET("/types/category/:category_id", promotionHandler.GetPromotionTypesByCategoryID)
		sellerPromotions.GET("/types/:type_id", promotionHandler.GetPromotionTypeByID)
		sellerPromotions.GET("/", promotionHandler.GetAllPromotions)
		sellerPromotions.GET("/:promotion_id", promotionHandler.GetPromotionByID)
		// Sellers may only create or change promotions for their own shop.
		sellerPromotions.POST("/", adminHandler.RequireOwner(domain.OwnedShop, handler.IDFromJSONBody("shop_id")), promotionHandler.CreatePromotion)
		sellerPromotions.PUT("/:promotion_id", adminHandler.RequireOwner(domain.OwnedPromotion, handler.IDFromParam("promotion_id")), promotionHandler.UpdatePromotion)
		sellerPromotions.DELETE("/:promotion_id", adminHandler.RequireOwner(domain.OwnedPromotion, handler.IDFromParam("promotion_id")), promotionHandler.DeletePromotion)
	}

	api.Use(middleware.AuthenticateAdmin())

	// staffOnly limits a route to Locazar platform staff. Seller and customer
	// accounts also hold admin tokens, so every admin-portal-only route in
	// this shared tree must carry it (or RequirePermission). None of these
	// routes is called by the seller apps (Flutter or iOS) or customer apps.
	staffOnly := adminHandler.RequireStaff()
	// staffWrites keeps reads open (the seller apps read the catalogue) and
	// limits create/update/delete to staff.
	staffWrites := adminHandler.RequireStaffForWrites()
	{
		// Common routes
		api.GET("/banner", offerHandler.GetBanners)
		// Dashboard stats
		api.GET("/dashboard/stats", staffOnly, adminHandler.GetDashboardStats)
		// Dashboard growth series (per-day sellers/customers, default last 7 days)
		api.GET("/dashboard/growth", staffOnly, adminHandler.GetDashboardGrowth)
		// user side
		user := api.Group("/users", staffOnly)
		{
			user.GET("/", adminHandler.GetAllUsers)
			user.PATCH("/block", adminHandler.BlockUser)
		}

		platformUsers := api.Group("/platform-users", adminHandler.RequirePermission(domain.PermCanManageAdmins))
		{
			platformUsers.GET("/", platformUserHandler.ListAdmins)
			platformUsers.POST("/", platformUserHandler.CreateAdmin)
			platformUsers.PATCH("/:admin_id/role", platformUserHandler.UpdateAdminRole)
			platformUsers.PATCH("/:admin_id/deactivate", platformUserHandler.DeactivateAdmin)
			platformUsers.PUT("/:admin_id", platformUserHandler.UpdateAdmin)
			platformUsers.DELETE("/:admin_id", platformUserHandler.DeleteAdmin)

			// Sales Executive: shops attached to this platform user via
			// referral coupon. Self-serve (a Sales Executive viewing their
			// own attachments) or super-admin viewing any executive's.
			platformUsers.GET("/:admin_id/shops", adminHandler.ListShopsForSalesExecutive)
		}

		// Self-serve identity+permissions — the admin-portal calls this right
		// after login (and on session restore) since permissions are now
		// DB-driven per role rather than a static frontend lookup table.
		api.GET("/me", adminHandler.GetMyPermissions)

		// Custom roles + per-role permission set, assignable to platform
		// users in place of the old fixed 4-role enum.
		roles := api.Group("/roles", adminHandler.RequirePermission(domain.PermCanManageAdmins))
		{
			roles.GET("/", adminHandler.ListRoles)
			roles.POST("/", middleware.TrimSpaces(), adminHandler.CreateRole)
			roles.GET("/:role_id", adminHandler.GetRole)
			roles.PUT("/:role_id", middleware.TrimSpaces(), adminHandler.UpdateRole)
			roles.DELETE("/:role_id", adminHandler.DeleteRole)
		}

		// Category requests: a seller asking for a department/category
		// that's missing (seller-app "More" section). Create/mine are
		// shared with seller-app (no RequirePermission — sellers carry a
		// blank role and would bypass it anyway, but kept explicit here for
		// clarity); the review-queue list/update are admin-portal only.
		categoryRequests := api.Group("/category-requests")
		{
			categoryRequests.POST("/", middleware.TrimSpaces(), adminHandler.CreateCategoryRequest)
			categoryRequests.GET("/mine", adminHandler.ListMyCategoryRequests)
			categoryRequests.GET("/", adminHandler.RequirePermission(domain.PermCanManageCatalog), adminHandler.ListCategoryRequests)
			categoryRequests.PATCH("/:request_id/status", adminHandler.RequirePermission(domain.PermCanManageCatalog), middleware.TrimSpaces(), adminHandler.UpdateCategoryRequestStatus)
		}

		// Sales Executive referral program — CRUD over the shop<->platform
		// user attachments created automatically when a seller enters a
		// valid referral coupon ID during shop onboarding (see CreateShop).
		referrals := api.Group("/referrals", adminHandler.RequirePermission(domain.PermCanManageAdmins))
		{
			referrals.GET("/", adminHandler.ListShopReferrals)
			referrals.POST("/", adminHandler.CreateShopReferral)
			referrals.GET("/:referral_id", adminHandler.GetShopReferral)
			referrals.PUT("/:referral_id", adminHandler.UpdateShopReferral)
			referrals.DELETE("/:referral_id", adminHandler.DeleteShopReferral)
		}

		//department
		department := api.Group("/departments", staffWrites)
		{
			department.GET("/:department_id", middleware.TrimSpaces(), productHandler.GetDepartmentByID)
			department.POST("/", middleware.TrimSpaces(), productHandler.CreateDepartment)
			department.PUT("/:department_id", middleware.TrimSpaces(), productHandler.UpdateDepartment)
			department.DELETE("/:department_id", productHandler.DeleteDepartment)
			// Shared by admin-portal + seller app: admin-portal sees the reserved
			// "All" department (to manage it), sellers don't (role-based).
			department.GET("/", middleware.TrimSpaces(), productHandler.GetAllDepartmentsForAdmin)

			// category
			category := department.Group("/:department_id/categories")
			{
				category.GET("/", productHandler.GetAllCategoriesByDepartmentID)
				category.POST("/", middleware.TrimSpaces(), productHandler.CreateCategory)
				category.PUT("/:category_id", middleware.TrimSpaces(), productHandler.UpdateCategory)
				category.DELETE("/:category_id", productHandler.DeleteCategory)

				// Category images for a specific category
				categoryImages := category.Group("/:category_id/images")
				{
					categoryImages.POST("/", middleware.TrimSpaces(), productHandler.SaveCategoryImage)
					categoryImages.GET("/", productHandler.GetAllCategoryImages)
					categoryImages.GET("/:image_id", productHandler.GetCategoryImageByID)
					categoryImages.PUT("/:image_id", middleware.TrimSpaces(), productHandler.UpdateCategoryImage)
					categoryImages.DELETE("/:image_id", productHandler.DeleteCategoryImage)
				}

				// Sub-categories for a specific category
				subCategory := category.Group("/:category_id/sub-categories")
				{
					subCategory.POST("/", middleware.TrimSpaces(), productHandler.CreateSubCategory)
					subCategory.PUT("/:sub_category_id", middleware.TrimSpaces(), productHandler.UpdateSubCategory)
					subCategory.DELETE("/:sub_category_id", subattrs.InvalidateOnWrite(), productHandler.DeleteSubCategory)
					subCategory.GET("/", productHandler.GetAllSubCategoriesByCategoryID)

					// Sub type attributes for a specific subcategory
					// Any successful change to attributes or options clears the
					// seller-side attribute cache (subattrs).
					subTypeAttr := subCategory.Group("/:sub_category_id/attributes", subattrs.InvalidateOnWrite())
					{
						subTypeAttr.POST("/", middleware.TrimSpaces(), productHandler.SaveSubTypeAttribute)
						subTypeAttr.GET("/", productHandler.GetAllSubTypeAttributes)
						subTypeAttr.GET("/:attribute_id", productHandler.GetSubTypeAttributeByID)
						subTypeAttr.PUT("/:attribute_id", middleware.TrimSpaces(), productHandler.UpdateSubTypeAttribute)
						subTypeAttr.DELETE("/:attribute_id", productHandler.DeleteSubTypeAttribute)

						// Sub type attribute options for a specific attribute
						attrOption := subTypeAttr.Group("/:attribute_id/options")
						{
							attrOption.POST("/", middleware.TrimSpaces(), productHandler.SaveSubTypeAttributeOption)
							attrOption.GET("/", productHandler.GetAllSubTypeAttributeOptions)
							attrOption.GET("/:option_id", productHandler.GetSubTypeAttributeOptionByID)
							attrOption.PUT("/:option_id", middleware.TrimSpaces(), productHandler.UpdateSubTypeAttributeOption)
							attrOption.DELETE("/:option_id", productHandler.DeleteSubTypeAttributeOption)
						}
					}
				}

				// Variations for a specific category (sibling to subCategory, not child)
				variation := category.Group("/:category_id/variations")
				{
					variation.POST("/", middleware.TrimSpaces(), productHandler.SaveVariation)
					variation.GET("/", productHandler.GetAllVariations)

					variationOption := variation.Group("/:variation_id/options")
					{
						variationOption.POST("/", middleware.TrimSpaces(), productHandler.SaveVariationOption)
					}
				}
			}
		}
		// flat delete routes used by admin-portal
		api.DELETE("/categories/:category_id", staffOnly, productHandler.DeleteCategory)
		api.DELETE("/sub-categories/:sub_category_id", staffOnly, productHandler.DeleteSubCategory)

		// brand
		brand := api.Group("/brands", staffWrites)
		{
			brand.POST("", branHandler.Save)
			brand.GET("", branHandler.FindAll)
			brand.GET("/:brand_id", branHandler.FindOne)
			brand.PUT("/:brand_id", branHandler.Update)
			brand.DELETE("/:brand_id", branHandler.Delete)
		}
		// product
		product := api.Group("/products")
		{
			// product.GET("/", productHandler.GetAllProductsAdmin)
			product.GET("/filters/:shop_id", productHandler.FindProductItemFilters)
			product.GET("/:product_id", productHandler.GetProductByID)
			product.POST("/", middleware.TrimSpaces(), productHandler.SaveProduct)
			product.PUT("/", middleware.TrimSpaces(), productHandler.UpdateProduct)

		}

		productItem := api.Group("/items")
		{
			productItem.POST("/ai-suggest-listing", productHandler.SuggestProductListing)
			productItem.GET("", productHandler.GetAllProductItemsAdmin())
			productItem.GET("/lowViewproductitems", productHandler.FindLowViewProductItems)
			productItem.GET("/shop/:shop_id", productHandler.GetProductItemsByShopID())
			// Sellers may only add items to, and change items of, their own shop.
			productItem.POST("", adminHandler.RequireOwner(domain.OwnedShop, handler.IDFromForm("shop_id")), productHandler.SaveProductItem)
			productItem.GET("/:product_item_id", productHandler.GetProductItemByID)
			productItem.DELETE("/:product_item_id", adminHandler.RequireOwner(domain.OwnedProductItem, handler.IDFromParam("product_item_id")), productHandler.DeleteProductItem)
			productItem.PUT("/:product_item_id", adminHandler.RequireOwner(domain.OwnedProductItem, handler.IDFromParam("product_item_id")), productHandler.UpdateProductItem)
			productItem.PATCH("/:product_item_id/stock", adminHandler.RequireOwner(domain.OwnedProductItem, handler.IDFromParam("product_item_id")), productHandler.UpdateProductItemStock)
			// productItem.GET("/lowViewproductitems", productHandler.FindLowViewProductItems)

			productView := productItem.Group("/:product_item_id/view")
			{
				productView.GET("/", productHandler.GetProductItemViewCount)
			}

		}
		// 	// order
		order := api.Group("/orders", staffOnly)
		{
			order.GET("/all", orderHandler.GetAllShopOrders)
			order.GET("/:shop_order_id/items", orderHandler.GetAllOrderItemsAdmin())
			order.PUT("/", orderHandler.UpdateOrderStatus)

			status := order.Group("/statuses")
			{
				status.GET("/", orderHandler.GetAllOrderStatuses)
			}

			//return requests
			order.GET("/returns", orderHandler.GetAllOrderReturns)
			order.GET("/returns/pending", orderHandler.GetAllPendingReturns)
			order.PUT("/returns/pending", orderHandler.UpdateReturnRequest)
		}

		// payment_method
		paymentMethod := api.Group("/payment-methods", staffOnly)
		{
			paymentMethod.GET("/", paymentHandler.GetAllPaymentMethodsAdmin())
			// paymentMethod.POST("/", paymentHandler.AddPaymentMethod)
			paymentMethod.PUT("/", paymentHandler.UpdatePaymentMethod)
		}

		// offer
		offer := api.Group("/offers")
		{

			offer.POST("/", middleware.TrimSpaces(), offerHandler.SaveOffer) // add a new offer
			offer.GET("/", offerHandler.GetAllOffers)                        // get all offers
			offer.DELETE("/:product_item_id", offerHandler.RemoveOffer)
			offer.POST("/shop/:shop_id", middleware.TrimSpaces(), offerHandler.ApplyOfferToShop)
			offer.GET("/shop/:shop_id", offerHandler.GetShopOffersByShopID)
			offer.GET("/category", offerHandler.GetAllCategoryOffers)                        // to get all offers of categories
			offer.POST("/category", middleware.TrimSpaces(), offerHandler.SaveCategoryOffer) // add offer for categories
			offer.PATCH("/category", offerHandler.ChangeCategoryOffer)
			offer.DELETE("/category/:offer_category_id", offerHandler.RemoveCategoryOffer)

			offer.GET("/products", offerHandler.GetAllProductsOffers)                                // to get all offers of products
			offer.POST("/products_item", middleware.TrimSpaces(), offerHandler.SaveProductItemOffer) // add offer for products
			offer.PATCH("/products", offerHandler.ChangeProductOffer)
			offer.DELETE("/products/:offer_product_id", offerHandler.RemoveProductOffer)
			offer.GET("/active", offerHandler.GetActiveOffers)
			offer.GET("/post-login-offer", offerHandler.PostLoginOffer)
		}

		// coupons
		coupons := api.Group("/coupons", adminHandler.RequirePermission(domain.PermCanManageMarketing))
		{
			coupons.POST("/", middleware.TrimSpaces(), couponHandler.SaveCoupon)
			coupons.GET("/", couponHandler.GetAllCouponsAdmin)
			coupons.PUT("/", middleware.TrimSpaces(), couponHandler.UpdateCoupon)
		}

		// sales report
		sales := api.Group("/sales", staffOnly)
		{
			sales.GET("/", adminHandler.GetFullSalesReport)
		}

		// stock
		stock := api.Group("/stocks", staffOnly)
		{
			stock.GET("/", stockHandler.GetAllStocks)

			stock.PATCH("/", stockHandler.UpdateStock)
		}

		// advertisement
		advertisement := api.Group("/advertisements", adminHandler.RequirePermission(domain.PermCanManageMarketing))
		{
			advertisement.POST("/", middleware.TrimSpaces(), adminHandler.CreateAdvertisement)
			advertisement.PUT("/:advertisement_id", middleware.TrimSpaces(), adminHandler.UpdateAdvertisement)
			advertisement.DELETE("/:advertisement_id", adminHandler.DeleteAdvertisement)
		}

		// advertisement requests (raised by sellers, reviewed by admins)
		advertisementRequest := api.Group("/advertisement-requests")
		{
			advertisementRequest.GET("/pricing", adminHandler.GetAdvertisementPricePlans)
			advertisementRequest.POST("/", middleware.TrimSpaces(), adminHandler.CreateAdvertisementRequest)
			advertisementRequest.GET("/", adminHandler.GetAllAdvertisementRequests)
			advertisementRequest.GET("/:request_id", adminHandler.GetAdvertisementRequestByID)
			advertisementRequest.PUT("/:request_id", middleware.TrimSpaces(), adminHandler.UpdateAdvertisementRequest)
			advertisementRequest.DELETE("/:request_id", adminHandler.DeleteAdvertisementRequest)

			// payment flow (seller pays for an approved request)
			advertisementRequest.GET("/:request_id/invoice", adminHandler.GetAdvertisementRequestInvoice)
			advertisementRequest.POST("/:request_id/create-order", adminHandler.CreateAdvertisementPaymentOrder)
			advertisementRequest.POST("/verify-payment", adminHandler.VerifyAdvertisementPayment)
			advertisementRequest.POST("/payment-failed", adminHandler.AdvertisementPaymentFailed)
		}

		// advertisement pricing configuration (managed from the admin panel)
		advertisementPricing := api.Group("/advertisement-pricing", adminHandler.RequirePermission(domain.PermCanManageMarketing))
		{
			advertisementPricing.GET("", adminHandler.GetAdvertisementPricing)
			advertisementPricing.POST("/plans", middleware.TrimSpaces(), adminHandler.CreateAdvertisementPlan)
			advertisementPricing.PUT("/plans/:plan_id", middleware.TrimSpaces(), adminHandler.UpdateAdvertisementPlan)
			advertisementPricing.DELETE("/plans/:plan_id", adminHandler.DeleteAdvertisementPlan)
			advertisementPricing.PUT("/config", adminHandler.UpdateAdvertisementPricingConfig)
		}

		// feature flags (managed from the admin panel; clients read /api/feature-flags)
		featureFlags := api.Group("/feature-flags", adminHandler.RequirePermission(domain.PermCanManageSettings))
		{
			featureFlags.GET("/", adminHandler.ListFeatureFlags)
			featureFlags.POST("/", middleware.TrimSpaces(), adminHandler.CreateFeatureFlag)
			featureFlags.PUT("/:flag_id", middleware.TrimSpaces(), adminHandler.UpdateFeatureFlag)
			featureFlags.DELETE("/:flag_id", adminHandler.DeleteFeatureFlag)
		}

		// app configs (managed from the admin panel)
		appConfigs := api.Group("/app-configs", adminHandler.RequirePermission(domain.PermCanManageSettings))
		{
			appConfigs.GET("/", adminHandler.ListAppConfigs)
			appConfigs.GET("/:config_key", adminHandler.GetAppConfigByKey)
			appConfigs.POST("/", middleware.TrimSpaces(), adminHandler.CreateAppConfig)
			appConfigs.PUT("/:config_id", middleware.TrimSpaces(), adminHandler.UpdateAppConfig)
			appConfigs.DELETE("/:config_id", adminHandler.DeleteAppConfig)
		}

		// Global structured app config (CDN, feature flags, HTTP, image upload, AI) — single JSON blob
		api.GET("/config", adminHandler.RequirePermission(domain.PermCanManageSettings), adminHandler.GetGlobalConfig)
		api.PUT("/config", adminHandler.RequirePermission(domain.PermCanManageSettings), middleware.TrimSpaces(), adminHandler.UpdateGlobalConfig)

		// Seller onboarding wizard text/copy — single JSON blob (see also the
		// public GET /api/onboarding-copy registered directly in server.go)
		api.GET("/onboarding-copy", adminHandler.RequirePermission(domain.PermCanManageSettings), adminHandler.GetOnboardingCopy)
		api.PUT("/onboarding-copy", adminHandler.RequirePermission(domain.PermCanManageSettings), middleware.TrimSpaces(), adminHandler.UpdateOnboardingCopy)

		// help center — contact settings + FAQs (managed from the admin panel)
		help := api.Group("/help", adminHandler.RequirePermission(domain.PermCanManageSettings))
		{
			help.GET("/settings", adminHandler.GetHelpSettings)
			help.PUT("/settings", middleware.TrimSpaces(), adminHandler.UpdateHelpSettings)
			help.GET("/faqs", adminHandler.ListHelpFAQs)
			help.POST("/faqs", middleware.TrimSpaces(), adminHandler.CreateHelpFAQ)
			help.PUT("/faqs/:faq_id", middleware.TrimSpaces(), adminHandler.UpdateHelpFAQ)
			help.DELETE("/faqs/:faq_id", adminHandler.DeleteHelpFAQ)
		}

		// subscription plans (managed from the admin panel)
		subscriptionPlans := api.Group("/subscription-plans", adminHandler.RequirePermission(domain.PermCanManageSettings))
		{
			subscriptionPlans.GET("/", adminHandler.ListSubscriptionPlans)
			subscriptionPlans.POST("/", middleware.TrimSpaces(), adminHandler.CreateSubscriptionPlan)
			subscriptionPlans.PUT("/:plan_id", middleware.TrimSpaces(), adminHandler.UpdateSubscriptionPlan)
			subscriptionPlans.DELETE("/:plan_id", adminHandler.DeleteSubscriptionPlan)
		}

		// Subscription pricing — GST rate applied at checkout (admin panel)
		subscriptionPricing := api.Group("/subscription-pricing", adminHandler.RequirePermission(domain.PermCanManageSettings))
		{
			subscriptionPricing.GET("/gst", adminHandler.GetSubscriptionGSTConfig)
			subscriptionPricing.PUT("/gst", middleware.TrimSpaces(), adminHandler.UpdateSubscriptionGSTConfig)
		}

		// Company billing profile — the issuer details printed on every
		// subscription invoice (admin panel)
		companyBillingProfile := api.Group("/company-billing-profile", adminHandler.RequirePermission(domain.PermCanManageSettings))
		{
			companyBillingProfile.GET("", invoiceHandler.GetCompanyBillingProfile)
			companyBillingProfile.PUT("", middleware.TrimSpaces(), invoiceHandler.UpdateCompanyBillingProfile)
		}

		// Subscription invoices — admin listing and download of any
		// seller's tax invoice (admin panel)
		subscriptionInvoices := api.Group("/subscription-invoices", adminHandler.RequirePermission(domain.PermCanManageSettings))
		{
			subscriptionInvoices.GET("", invoiceHandler.ListInvoices)
			subscriptionInvoices.GET("/:invoice_id/download", invoiceHandler.AdminDownloadInvoice)
		}

		// Shop details
		sellers := api.Group("/sellers", adminHandler.RequirePermission(domain.PermCanManageAdmins))
		{
			sellers.PUT("/:admin_id/product-limit", middleware.TrimSpaces(), adminHandler.UpdateSellerProductLimit)
		}

		// Shop subscription list + grant — must be declared before the /shops
		// group so the /shop-subscriptions path is not ambiguous.
		api.GET("/shop-subscriptions", staffOnly, adminHandler.GetShopSubscriptions)

		shop := api.Group("/shops")
		{
			shop.POST("/", adminHandler.CreateShop)
			shop.GET("/", staffOnly, adminHandler.GetAllShops)
			shop.GET("/search", staffOnly, adminHandler.SearchShops)
			shop.GET("/conflicts", staffOnly, adminHandler.GetShopConflicts)
			shop.GET("/:shop_id", staffOnly, adminHandler.GetShopByID)
			shop.PUT("/", adminHandler.UpdateShop)
			shop.PUT("/:shop_id", adminHandler.UploadShopById)
			shop.GET("/shop_details", adminHandler.GetShopByOwnerID)
			shop.POST("/verify", staffOnly, adminHandler.VerifyShop)
			shop.POST("/submit-for-review", adminHandler.SubmitShopForReview)
			shop.POST("/:shop_id/approve", staffOnly, adminHandler.ApproveShop)
			shop.POST("/:shop_id/reject", staffOnly, adminHandler.RejectShop)
			shop.POST("/:shop_id/subscription", staffOnly, adminHandler.AdminGrantSubscription)
			shop.GET("/verify-status", adminHandler.GetVerificationStatus)

			shop.POST("/upload-profile-image", middleware.AuthenticateAdmin(), adminHandler.UploadAdminProfileImage)
			shop.PUT("/upload-profile-image/:shop_id", middleware.AuthenticateAdmin(), adminHandler.UploadAdminProfileImage)
			shop.GET("/shop-profile-image/:shop_id", middleware.AuthenticateAdmin(), adminHandler.GetShopProfileImageById)
			document := shop.Group("/business-document")
			{
				document.POST("/send-otp", adminHandler.UploadShopDocument)
				document.POST("/verify-otp", adminHandler.VerifyShopDocument)
				document.POST("/upload", middleware.AuthenticateAdmin(), adminHandler.UploadBusinessDocument)
				document.POST("/verify-pan", adminHandler.VerifyBusinessPAN)
				document.POST("/upload-pan-images", adminHandler.UploadPANImages)
			}

			address := shop.Group("/address-details")
			{
				address.POST("/save", adminHandler.UploadAddress)
			}

			// Phone number change on the shop profile — OTP-gated so a new
			// number can never be saved without proving ownership first.
			phone := shop.Group("/phone")
			{
				phone.POST("/send-otp", adminHandler.SendShopPhoneChangeOtp)
				phone.POST("/verify-otp", adminHandler.VerifyShopPhoneChangeOtp)
			}
			// social := shop.Group("/social")
			// {
			// 	social.GET(":shop_id", adminHandler.GetShopSocialDetails)
			// }
			shop.GET("/:shop_id/social", adminHandler.GetShopSocialDetails)
		}

		// Notification
		notification := api.Group("/notifications", adminHandler.RequirePermission(domain.PermCanSendNotifications))
		{
			notification.POST("/push", notificationHandler.SendPushNotification)
			notification.POST("/broadcast", notificationHandler.SendBroadcastNotification)
			// Raw-coordinate radius push. Replaces the old GET
			// /sendToUsersInRadius, which bound a JSON body on a GET and whose
			// repository never delivered anything.
			notification.POST("/radius", notificationHandler.SendRadiusAnnouncement)
			// "This shop just opened near you" — radius-targeted from the shop's
			// own pinned location, so the admin never re-types coordinates.
			notification.GET("/shop-launch/audience", notificationHandler.PreviewShopLaunchAudience)
			notification.POST("/shop-launch", notificationHandler.SendShopLaunchAnnouncement)
			notification.POST("/images", adminHandler.UploadNotificationImage)
			notification.GET("/images", adminHandler.ListNotificationImages)
		}

		// Onboarding nudges — the 4 automated reminders (add products, update
		// photo, update address, view shop link) a shop gets on a schedule
		// after going live. Actual sending happens in cmd/onboarding-nudges;
		// these routes only manage the editable templates + schedule.
		onboardingNudges := api.Group("/onboarding-nudges", adminHandler.RequirePermission(domain.PermCanSendNotifications))
		{
			onboardingNudges.GET("/templates", onboardingNudgeHandler.GetTemplates)
			onboardingNudges.PUT("/templates/:key", middleware.TrimSpaces(), onboardingNudgeHandler.UpdateTemplate)
			onboardingNudges.GET("/settings", onboardingNudgeHandler.GetSettings)
			onboardingNudges.PUT("/settings", onboardingNudgeHandler.UpdateSettings)
			onboardingNudges.GET("/stats", onboardingNudgeHandler.GetStats)
			onboardingNudges.GET("/shop-counts", onboardingNudgeHandler.GetShopCounts)
			// Manual trigger — the same sweep the in-process ticker runs every
			// 15 minutes (cmd/api/main.go), exposed for an out-of-band/on-demand
			// run from admin-portal.
			onboardingNudges.POST("/run-sweep", onboardingNudgeHandler.RunSweep)
			// One-time: anchors shops that went live before this feature existed.
			onboardingNudges.POST("/backfill", onboardingNudgeHandler.Backfill)
		}

		// Verification notifications — the admin-editable title/body/image/route
		// for the pushes VerifyShop/ApproveShop/RejectShop send to the seller
		// when an admin saves a document-verification decision.
		verificationNotifications := api.Group("/verification-notifications", adminHandler.RequirePermission(domain.PermCanSendNotifications))
		{
			verificationNotifications.GET("/templates", verificationNotificationHandler.GetTemplates)
			verificationNotifications.PUT("/templates/:key", middleware.TrimSpaces(), verificationNotificationHandler.UpdateTemplate)
		}

		// App update config — force-update settings for the seller/customer
		// apps (config_seller/app, config_customer/app in Firestore), read by
		// each app at startup. Previously Firebase-console-only; this exposes
		// the same doc to admin-portal.
		appUpdateConfig := api.Group("/app-update-config", adminHandler.RequirePermission(domain.PermCanSendNotifications))
		{
			appUpdateConfig.GET("/:platform", appUpdateConfigHandler.GetConfig)
			appUpdateConfig.PUT("/:platform", middleware.TrimSpaces(), appUpdateConfigHandler.UpdateConfig)
		}

		// Customer onboarding nudges — the same automated, templated sequence
		// for newly signed-up customers. Sending happens in the in-process ticker.
		// Poster nudge — daily WhatsApp poster (shop photo + promo text) sent to
		// 9636980448 for every shop that went active 24–48 h ago.
		// Actual sending happens in cmd/poster-nudge (Cloud Scheduler).
		posterNudge := api.Group("/poster-nudge", adminHandler.RequirePermission(domain.PermCanSendNotifications))
		{
			posterNudge.GET("/stats", posterNudgeAdminHandler.GetStats)
			posterNudge.POST("/run-sweep", posterNudgeAdminHandler.RunSweep)
		}

		customerNudges := api.Group("/customer-nudges", adminHandler.RequirePermission(domain.PermCanSendNotifications))
		{
			customerNudges.GET("/templates", customerNudgeHandler.GetTemplates)
			customerNudges.PUT("/templates/:key", middleware.TrimSpaces(), customerNudgeHandler.UpdateTemplate)
			customerNudges.GET("/settings", customerNudgeHandler.GetSettings)
			customerNudges.PUT("/settings", customerNudgeHandler.UpdateSettings)
			customerNudges.GET("/stats", customerNudgeHandler.GetStats)
			customerNudges.POST("/run-sweep", customerNudgeHandler.RunSweep)
		}

		// District growth nudge — nudges a merchant about a stronger active
		// peer shop within radius_km (same state, by default Rajasthan).
		// Automated via the daily in-process ticker in cmd/api/main.go;
		// run-sweep here is the same sweep, triggerable on demand.
		districtNudges := api.Group("/district-nudges", adminHandler.RequirePermission(domain.PermCanSendNotifications))
		{
			districtNudges.GET("/template", districtNudgeHandler.GetTemplate)
			districtNudges.PUT("/template", middleware.TrimSpaces(), districtNudgeHandler.UpdateTemplate)
			districtNudges.GET("/settings", districtNudgeHandler.GetSettings)
			districtNudges.PUT("/settings", districtNudgeHandler.UpdateSettings)
			districtNudges.POST("/run-sweep", districtNudgeHandler.RunSweep)
		}

		// Subscription expiry nudge — daily automated push to sellers whose
		// subscription is expiring within the configured window. Automated via
		// the daily in-process ticker in cmd/api/main.go; run-sweep here is the
		// same sweep, triggerable on demand from admin-portal.
		expiryNudges := api.Group("/subscription-expiry-nudges", adminHandler.RequirePermission(domain.PermCanSendNotifications))
		{
			expiryNudges.GET("/settings", subscriptionExpiryNudgeHandler.GetSettings)
			expiryNudges.PUT("/settings", subscriptionExpiryNudgeHandler.UpdateSettings)
			expiryNudges.GET("/template", subscriptionExpiryNudgeHandler.GetTemplate)
			expiryNudges.PUT("/template", subscriptionExpiryNudgeHandler.UpdateTemplate)
			expiryNudges.POST("/run-sweep", subscriptionExpiryNudgeHandler.RunSweep)
		}

		// Subscription expired nudge — daily automated push to sellers whose
		// subscription has ALREADY expired and who haven't renewed. Automated
		// via the daily in-process ticker; run-sweep is triggerable on demand.
		expiredNudges := api.Group("/subscription-expired-nudges", adminHandler.RequirePermission(domain.PermCanSendNotifications))
		{
			expiredNudges.GET("/settings", subscriptionExpiredNudgeHandler.GetSettings)
			expiredNudges.PUT("/settings", subscriptionExpiredNudgeHandler.UpdateSettings)
			expiredNudges.GET("/template", subscriptionExpiredNudgeHandler.GetTemplate)
			expiredNudges.PUT("/template", subscriptionExpiredNudgeHandler.UpdateTemplate)
			expiredNudges.POST("/run-sweep", subscriptionExpiredNudgeHandler.RunSweep)
			expiredNudges.POST("/whatsapp/send", subscriptionExpiredNudgeHandler.SendWhatsApp)
			expiredNudges.GET("/whatsapp/log", subscriptionExpiredNudgeHandler.GetWhatsAppLog)
			expiredNudges.GET("/whatsapp/templates", subscriptionExpiredNudgeHandler.GetWhatsAppTemplates)
		}

		customerWA := api.Group("/customer-whatsapp", adminHandler.RequirePermission(domain.PermCanSendNotifications))
		{
			customerWA.GET("/customers", customerWAHandler.ListCustomers)
			customerWA.POST("/whatsapp/send", customerWAHandler.SendWhatsApp)
			customerWA.GET("/whatsapp/log", customerWAHandler.GetLog)
			customerWA.GET("/whatsapp/sent", customerWAHandler.GetSentPhones)
			customerWA.GET("/whatsapp/templates", customerWAHandler.GetTemplates)
		}

		// Promotion category/type admin mutations (create/update types & categories)
		// are reserved for future admin-portal use. The read + seller-create paths
		// are now registered above under AuthenticateUser so seller tokens work.

		identity := api.Group("/identity-document")
		{
			identity.POST("/send-otp", adminHandler.AdminDocumentOtpSend)
			identity.POST("/verify-otp", adminHandler.AdminDocumentOtpVerify)
		}

		verification := api.Group("/verification", adminHandler.RequirePermission(domain.PermCanManageVerification))
		{
			verification.GET("/shop/:shop_id", adminHandler.GetVerificationStatus)
		}

		// Read-only: who is still using the apps, and the install base.
		api.GET("/activity", adminHandler.RequirePermission(domain.PermCanManageUsers),
			adminHandler.GetAppActivity)

		fcm := api.Group("/fcm")
		{
			fcm.POST("/token", fcmTokenHandler.SaveFcmToken)
			fcm.DELETE("/token", fcmTokenHandler.UnregisterFcmToken)
		}

		// Alert template admin CRUD
		alertTemplates := api.Group("/alert-templates", staffOnly)
		{
			alertTemplates.GET("", alertTemplateHandler.ListTemplates)
			alertTemplates.POST("", alertTemplateHandler.CreateTemplate)
			alertTemplates.PUT("/:key", alertTemplateHandler.UpdateTemplate)
			alertTemplates.DELETE("/:key", alertTemplateHandler.DeleteTemplate)
			alertTemplates.PATCH("/:key/toggle", alertTemplateHandler.ToggleTemplate)
			alertTemplates.POST("/seed", alertTemplateHandler.SeedDefaults)
		}

		// Job admin (read-only)
		jobs := api.Group("/jobs", staffOnly)
		{
			jobs.GET("/", jobHandler.GetAllJobs())
		}
		jobCategories := api.Group("/job-categories", staffOnly)
		{
			jobCategories.GET("/", jobCategoryHandler.GetAllJobCategories())
		}

		// Seller job postings — admin review and visibility control
		sellerJobs := api.Group("/seller-jobs", staffOnly)
		{
			sellerJobs.GET("/", jobHandler.AdminGetSellerJobPostings())
			sellerJobs.PUT("/:id/active", jobHandler.AdminSetSellerJobPostingActive())
		}

		// Guide video management
		guideVideos := api.Group("/guide-videos", staffOnly)
		{
			guideVideos.GET("", sellerGuideHandler.GetGuideVideos)
			guideVideos.POST("", sellerGuideHandler.UploadGuideVideo)
			guideVideos.PUT("", sellerGuideHandler.ReplaceGuideVideo)
			guideVideos.DELETE("", sellerGuideHandler.DeleteGuideVideo)
		}

		// Training video management
		trainingVideos := api.Group("/training-videos", staffOnly)
		{
			trainingVideos.GET("", sellerGuideHandler.GetTrainingVideos)
			trainingVideos.POST("", sellerGuideHandler.UploadTrainingVideo)
			trainingVideos.PUT("", sellerGuideHandler.ReplaceTrainingVideo)
			trainingVideos.DELETE("", sellerGuideHandler.DeleteTrainingVideo)
		}

		// Product upload guide video management (per-department, with a
		// "default" folder used as fallback for departments with none).
		productUploadGuideVideos := api.Group("/product-upload-guide-videos", staffOnly)
		{
			productUploadGuideVideos.GET("", sellerGuideHandler.GetProductUploadGuideVideos)
			productUploadGuideVideos.POST("", sellerGuideHandler.UploadProductUploadGuideVideo)
			productUploadGuideVideos.PUT("", sellerGuideHandler.ReplaceProductUploadGuideVideo)
			productUploadGuideVideos.DELETE("", sellerGuideHandler.DeleteProductUploadGuideVideo)
		}
	}

	// Badge counts for admin portal nav pills (all DB-backed counts in one call).
	api.GET("/badge-counts", middleware.AuthenticateAdmin(), staffOnly, notifyCustomerRequestHandler.BadgeCounts)

	// Notify-customer requests: sellers submit on completed/rejected deals;
	// admin portal lists and actions them.
	// POST is behind AuthenticateUser (sellers submit); GET/PATCH are admin-only.
	notifyReqs := api.Group("/notify-customer-requests")
	{
		notifyReqs.POST("", middleware.AuthenticateUser(), notifyCustomerRequestHandler.Submit)
		notifyReqs.GET("", middleware.AuthenticateAdmin(), staffOnly, notifyCustomerRequestHandler.List)
		notifyReqs.PATCH("/:id/action", middleware.AuthenticateAdmin(), staffOnly, notifyCustomerRequestHandler.MarkActioned)
	}

	// Shop product enquiries: submitted publicly by website visitors on shop profile pages;
	// admin portal lists them and can action (notify seller to add products).
	shopEnquiries := api.Group("/shop-product-enquiries")
	{
		shopEnquiries.GET("", middleware.AuthenticateAdmin(), staffOnly, shopProductEnquiryHandler.List)
		shopEnquiries.PATCH("/:id/action", middleware.AuthenticateAdmin(), staffOnly, shopProductEnquiryHandler.MarkActioned)
		shopEnquiries.POST("/:id/notify", middleware.AuthenticateAdmin(), staffOnly, shopProductEnquiryHandler.NotifyShop)
	}

	// WhatsApp relay chats — admin view of customer↔seller relay conversations.
	waChats := api.Group("/wa-chats")
	{
		waChats.GET("", middleware.AuthenticateAdmin(), staffOnly, waRelayHandler.ListChats)
		waChats.GET("/stats", middleware.AuthenticateAdmin(), staffOnly, waRelayHandler.Stats)
		waChats.GET("/:id", middleware.AuthenticateAdmin(), staffOnly, waRelayHandler.GetChat)
	}

	// Lead requests — submitted by customers from the SEO landing page;
	// admin portal lists and updates status.
	leadRequests := api.Group("/lead-requests")
	{
		leadRequests.GET("", middleware.AuthenticateAdmin(), staffOnly, leadRequestHandler.List)
		leadRequests.PATCH("/:id/status", middleware.AuthenticateAdmin(), staffOnly, leadRequestHandler.UpdateStatus)
	}

	shopActionLogs := api.Group("/shop/action-logs")
	{
		shopActionLogs.GET("", middleware.AuthenticateAdmin(), staffOnly, shopActionLogHandler.List)
	}
}
