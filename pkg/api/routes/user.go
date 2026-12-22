package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	handlerInterface "github.com/rohit221990/mandi-backend/pkg/api/handler/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
)

func UserRoutes(api *gin.RouterGroup, authHandler handlerInterface.AuthHandler, middleware middleware.Middleware,
	userHandler handlerInterface.UserHandler, cartHandler handlerInterface.CartHandler,
	productHandler handlerInterface.ProductHandler, paymentHandler handlerInterface.PaymentHandler,
	orderHandler handlerInterface.OrderHandler, couponHandler handlerInterface.CouponHandler,
	offerHandle handlerInterface.OfferHandler, stockHandler handlerInterface.StockHandler,
	branHandler handlerInterface.BrandHandler, notificationHandler handlerInterface.NotificationHandler,
	promotionHandler handlerInterface.PromotionHandler,
	subscriptionPaymentHandler handlerInterface.SubscriptionPaymentHandler,
	subscriptionHandler handlerInterface.SubscriptionHandler,
	searchHandler handlerInterface.SearchHandler,
	invoiceHandler handlerInterface.InvoiceHandler,
) {

	// Global Search — public, no auth required


	auth := api.Group("/auth")
	{
		signup := auth.Group("/sign-up")
		{
			signup.POST("/", authHandler.UserSignUp)
			signup.POST("/verify", authHandler.UserSignUpVerify)
			signup.POST("/resend-otp", authHandler.UserLoginOtpSend)
			signup.POST("/email/otp/send", authHandler.UserLoginOtpSendEmail)
		}

		login := auth.Group("/sign-in")
		{
			login.POST("/", authHandler.UserLogin)
			login.POST("/otp/send", authHandler.UserLoginOtpSend)
			login.POST("/otp/verify", authHandler.UserLoginOtpVerify)
		}

		goath := auth.Group("/google-auth")
		{
			goath.GET("/", authHandler.UserGoogleAuthLoginPage)
			goath.GET("/initialize", authHandler.UserGoogleAuthInitialize)
			goath.GET("/callback", authHandler.UserGoogleAuthCallBack)
		}

		auth.POST("/renew-access-token", authHandler.UserRenewAccessToken())

		// Guest session for the no-login web browse: mints a read-only guest
		// token so the app never calls the browse APIs unauthenticated. No OTP.
		auth.POST("/guest", authHandler.GuestLogin)

		// api.POST("/logout")

	}

	// Razorpay webhook — public, no auth middleware
	api.POST("/webhook/razorpay", subscriptionPaymentHandler.HandleWebhook)

	// Public directory listing for SEO pages (locazar.com/{city}/{category}) — no
	// auth. Read-only, public-safe fields only. Additive; existing routes below
	// are unaffected.
	api.GET("/public/shops", userHandler.PublicListShops)
	api.GET("/public/products", userHandler.PublicListProducts)
	// Public department list for the no-login web browse. Reuses GetAllDepartments,
	// which only reads the token for a log line (never requires it) — safe to serve
	// unauthenticated. Additive; the authenticated /departments route is unchanged.
	api.GET("/public/departments", productHandler.GetAllDepartments)
	// Website visitors opt in to broadcast push (all_users topic). Public and
	// additive; only accepts a well-formed FCM token and only ever joins that one topic.
	api.POST("/public/push/web-subscribe", handler.NewWebPushHandler().Subscribe)

	api.Use(middleware.AuthenticateUser())
	{

		globalSearch := api.Group("/global-search")
		{
			globalSearch.GET("/", searchHandler.GlobalSearch)
			globalSearch.GET("", searchHandler.GlobalSearch) // Support without trailing slash
			globalSearch.GET("/autocomplete", searchHandler.Autocomplete)
			globalSearch.GET("/autocomplete/", searchHandler.Autocomplete) // Support with trailing slash
		}

		// Taxonomy search — categories + sub-categories with their full
		// department path, used by the seller Add Product picker.
		taxonomy := api.Group("/taxonomy")
		{
			taxonomy.GET("/search", searchHandler.SearchTaxonomy)
			taxonomy.GET("/search/", searchHandler.SearchTaxonomy) // Support with trailing slash
		}

		// api.POST("/logout", userHandler.UserLogout)

		product := api.Group("/products")
		{
			// product.GET("/", productHandler.GetAllProductsUser)

			productItem := product.Group("/items")
			{
				product.GET("/:product_item_id", productHandler.GetProductItemByIDUser)
				productItem.GET("/", productHandler.GetAllProductItemsUser())
				productItem.GET("/:product_item_id", productHandler.GetProductItemByIDUser)
				productItem.GET("/:product_item_id/filters", productHandler.FindProductItemFilters)
			}

			product.GET("/search", productHandler.SearchProducts)
			product.GET("/suggestions", productHandler.GetProductSearchSuggestions)
			product.GET("/filters", productHandler.GetProductSearchFilters)
			product.GET("/locations", productHandler.GetProductSearchLocations)
			product.GET("/radius", productHandler.GetProductsByRadius)
			product.GET("/nearby", productHandler.GetNearbyProductsByPincode)
			product.GET("/shop/:shop_id", handler.ShopRefParam(), productHandler.GetAllProductItemsUser())

			productViewed := product.Group("/viewed-products")
			{
				productViewed.GET("/:product_item_id/view-count", productHandler.GetProductItemViewCount)
			}
			offer := product.Group("/offers")
			{
				offer.GET("/:offer_id", productHandler.GetProductItemsByOfferID)

			}
		}

		// 	// cart
		cart := api.Group("/carts")
		{
			cart.GET("/", cartHandler.GetCart)
			cart.POST("/:product_item_id", cartHandler.AddToCart)
			cart.PUT("/", cartHandler.UpdateCart)
			cart.DELETE("/:product_item_id", cartHandler.RemoveFromCart)

			cart.PATCH("/apply-coupon", couponHandler.ApplyCouponToCart)

			cart.GET("/checkout/payment-select-page", paymentHandler.CartOrderPaymentSelectPage)
			// 		cart.GET("/payment-methods", orderHandler.GetAllPaymentMethods)
			cart.POST("/place-order", orderHandler.SaveOrder)

			// 		//cart.GET("/checkout", userHandler.CheckOutCart, orderHandler.GetAllPaymentMethods)
			cart.POST("/place-order/cod", paymentHandler.PaymentCOD)

			// razorpay payment
			cart.POST("/place-order/razorpay-checkout", paymentHandler.RazorpayCheckout)
			cart.POST("/place-order/razorpay-verify", paymentHandler.RazorpayVerify)

			// 	stripe payment
			cart.POST("/place-order/stripe-checkout", paymentHandler.StripPaymentCheckout)
			cart.POST("/place-order/stripe-verify", paymentHandler.StripePaymentVeify)
		}

		// profile
		account := api.Group("/account")
		{
			account.GET("/", userHandler.GetProfile)
			account.PUT("/", userHandler.UpdateProfile)
			account.POST("upload-profile-image/:id", userHandler.UploadProfileImage)

			account.GET("/address", userHandler.GetAllAddresses) // to show all address and // show countries
			account.POST("/address", userHandler.SaveAddress)    // to add a new address
			account.PUT("/address", userHandler.UpdateAddress)   // to edit address
			// account.DELETE("/address", userHandler.DeleteAddress)

			//wishlist
			wishList := account.Group("/wishlist")
			{
				wishList.GET("/", userHandler.GetWishList)
				wishList.POST("/:product_item_id", userHandler.SaveToWishList)
				wishList.DELETE("/:product_item_id", userHandler.RemoveFromWishList)
			}

			wallet := account.Group("/wallet")
			{
				wallet.GET("/", orderHandler.GetUserWallet)
				wallet.GET("/transactions", orderHandler.GetUserWalletTransactions)
			}

			coupons := account.Group("/coupons")
			{
				coupons.GET("/", couponHandler.GetAllCouponsForUser)
			}
		}

		paymentMethod := api.Group("/payment-methods")
		{
			paymentMethod.GET("/", paymentHandler.GetAllPaymentMethodsUser())
		}

		// 	// order
		orders := api.Group("/orders")
		{
			orders.GET("/", orderHandler.GetUserOrder)                               // get all order list for user
			orders.GET("/:shop_order_id/items", orderHandler.GetAllOrderItemsUser()) //get order items for specific order

			orders.POST("/return", orderHandler.SubmitReturnRequest)
			orders.POST("/:shop_order_id/cancel", orderHandler.CancelOrder) // cancel an order
		}

		// Product Search
		search := api.Group("/search")
		{
			search.GET("/", productHandler.SearchProducts)
			search.GET("/suggestions", productHandler.GetProductSearchSuggestions)
			search.GET("/filters", productHandler.GetProductSearchFilters)
			search.GET("/locations", productHandler.GetProductSearchLocations)
		}

		// Shop Search - Unified endpoint supporting: name search, geolocation (lat+lng+radius), and pincode filtering
		shop := api.Group("/shop")
		{
			shop.GET("/search", userHandler.SearchShopList)
			shop.GET("/:shop_id", handler.ShopRefParam(), userHandler.GetShopByID)
			shop.GET("/:shop_id/social", handler.ShopRefParam(), userHandler.GetShopSocialDetails)
			// shop.GET("/:shop_id", productHandler.GetProductItemsByShopID())
		}

		social := api.Group("/social")
		{
			follow := social.Group("/follow")
			{
				follow.POST("/shop/:shop_id", handler.ShopRefParam(), userHandler.FollowShop)
				follow.DELETE("/shop/:shop_id", handler.ShopRefParam(), userHandler.UnfollowShop)
				follow.GET("/shop/:shop_id/is-following", handler.ShopRefParam(), userHandler.IsFollowingShop)
				follow.GET("/my-shops", userHandler.GetMyFollowedShops)
				follow.GET("/:id", userHandler.GetFollowedShops)       // get list of shops the user is following
				follow.GET("/shop/:shop_id", handler.ShopRefParam(), userHandler.GetFollowers) // backward compat - get list of shops the user is following
			}

			// Unified endpoint for creating/updating shop rating and review together
			// Payload: rating (number, optional), review (text, optional), comments (text, optional), shop_id, customer_id
			feedback := social.Group("/feedback")
			{
				feedback.POST("/shop/:shop_id", handler.ShopRefParam(), userHandler.SaveShopRatingAndReview)    // Create rating and review in single call
				feedback.PUT("/shop/:shop_id", handler.ShopRefParam(), userHandler.SaveShopRatingAndReview)     // Update rating and review
				feedback.PATCH("/shop/:shop_id", handler.ShopRefParam(), userHandler.SaveShopRatingAndReview)   // Update rating and review
				feedback.GET("/shop/:shop_id", handler.ShopRefParam(), userHandler.GetShopFeedback)             // Get rating and review
				feedback.GET("/shop/:shop_id/summary", handler.ShopRefParam(), userHandler.GetShopFeedbackSummary)
			}

			// Legacy endpoints for backward compatibility
			rating := social.Group("/rating")
			{
				rating.POST("/shop/:shop_id", handler.ShopRefParam(), userHandler.RateShop)
				rating.GET("/shop/:shop_id", handler.ShopRefParam(), userHandler.GetAllShopRatings)
				rating.PUT("/shop/:shop_id", handler.ShopRefParam(), userHandler.RateShop)   // backward compat
				rating.PATCH("/shop/:shop_id", handler.ShopRefParam(), userHandler.RateShop) // backward compat
				rating.GET("/shop/:shop_id/average-rating", handler.ShopRefParam(), userHandler.GetShopAverageRating)
				rating.GET("/shop/:shop_id/rating-distribution", handler.ShopRefParam(), userHandler.GetShopRatingDistribution)
			}

			review := social.Group("/review")
			{
				review.POST("/shop/:shop_id", handler.ShopRefParam(), userHandler.ReviewShop)
				review.GET("/shop/:shop_id", handler.ShopRefParam(), userHandler.GetUserShopReview)
				review.PUT("/shop/:shop_id", handler.ShopRefParam(), userHandler.ReviewShop)
				review.PATCH("/shop/:shop_id", handler.ShopRefParam(), userHandler.ReviewShop)
				review.GET("/shop/:shop_id/reviews", handler.ShopRefParam(), userHandler.GetAllShopReviews)
			}

			like := social.Group("/like")
			{
				like.POST("/shop/:shop_id", handler.ShopRefParam(), userHandler.LikeShop)
				like.DELETE("/shop/:shop_id", handler.ShopRefParam(), userHandler.UnlikeShop)
				like.GET("/shop/:shop_id/is-liked", handler.ShopRefParam(), userHandler.IsLikedShop)
				like.GET("/:id", userHandler.GetLikedShops)
			}

			// Insert follower, following, like, rating, review count in shop details response to avoid multiple calls from client
		}

		// Shop by Category
		category := api.Group("/categories")
		{
			category.GET("/", productHandler.GetAllCategories)
			category.GET("/:category_id/products", productHandler.GetProductsByCategory)
			category.GET("/:category_id/product-items", userHandler.GetProductItemsByCategory)
		}

		// Sub-categories product items
		subCategory := api.Group("/sub-categories")
		{
			subCategory.GET("/:sub_category_id/product-items", userHandler.GetProductItemsBySubCategory)
		}

		// Shops (by admin id) product items
		shops := api.Group("/shops")
		{
			shops.GET("/:admin_id/products", userHandler.GetProductItemsByShop)
		}

		// Shop by Brand
		brand := api.Group("/brands")
		{
			brand.GET("/", productHandler.GetAllBrands)
			brand.GET("/:brand_id/products", productHandler.GetProductsByBrand)
		}

		// Shop by Offers
		offer := api.Group("/offers")
		{
			offer.GET("/", offerHandle.GetAllOffers)                 // get all offers
			offer.GET("/category", offerHandle.GetAllCategoryOffers) // to get all offers of categories
			offer.GET("/active", offerHandle.GetActiveOffers)        // get active offers

		}

		// Shop Search Filters
		filters := api.Group("/filters")
		{
			filters.GET("/categories", productHandler.GetCategoryFilters)
			filters.GET("/brands", productHandler.GetBrandFilters)
			filters.GET("/location", productHandler.GetLocationFilter)
		}

		// Shop by Location
		location := api.Group("/locations")
		{
			location.GET("/", productHandler.GetProductsByLocation)
			location.GET("/areas", productHandler.GetAllAreas)
			location.GET("/cities", productHandler.GetAllCities)
			location.GET("/states", productHandler.GetAllStates)
			location.GET("/countries", productHandler.GetAllCountries)
			location.GET("/pincodes", productHandler.GetAllPincodes)
			location.GET("/states/:state_id/cities", productHandler.GetCitiesByState)
			location.GET("/cities/:city_id/areas", productHandler.GetAreasByCity)
			location.GET("/areas/:area_id/pincodes", productHandler.GetPincodesByArea)
			location.GET("/pincodes/:pincode_id/location", productHandler.GetLocationByPincode)
		}

		notification := api.Group("/notifications")
		{
			notification.POST("/", notificationHandler.SaveNotification)
			notification.GET("/", notificationHandler.GetNotificationsBy)
			notification.PATCH("/:notification_id/read", notificationHandler.MarkNotificationAsRead)
			notification.PUT("/:notification_id/read", notificationHandler.MarkNotificationAsRead) // backward compat
			notification.POST("/register-token", notificationHandler.RegisterDeviceToken)
			notification.DELETE("/unregister-token", notificationHandler.UnregisterDeviceToken)
			notification.POST("/generateFCMToken", notificationHandler.GenerateFCMToken) // backward compat
			// Seller sends a one-time push reminder to the customer on an enquiry.
			notification.POST("/enquiry-reminder", notificationHandler.SendEnquiryReminder)
			// Seller sends a one-time "deal ready, come pick it up" push after a deal is accepted.
			notification.POST("/deal-pickup-reminder", notificationHandler.SendDealPickupReminder)
		}

		feedback := api.Group("/feedback")
		{
			feedback.POST("/shop", orderHandler.SubmitShoppingFeedback)
		}

		viewedProducts := api.Group("/viewed-products")
		{
			viewedProducts.POST("/:product_item_id", productHandler.IncrementProductItemViewCount)
			viewedProducts.GET("/:product_item_id/view-count", productHandler.GetProductItemViewCount)
		}

		department := api.Group("/departments")
		{
			department.GET("/", productHandler.GetAllDepartments)

			category := department.Group("/:department_id/categories")
			{
				category.GET("/", productHandler.GetAllCategoriesByDepartmentID)
				subCategory := category.Group("/:category_id/sub-categories")
				{
					subCategory.GET("/", productHandler.GetAllSubCategoriesByCategoryID)
					subCategory.GET("/:category_id/subcategories", productHandler.GetAllSubCategoriesByCategoryID)
				}
			}
		}

		// Job search
		// jobs := api.Group("/jobs")
		// {
		// 	jobs.GET("/", userHandler.GetAllJobs)
		// 	jobs.POST("/apply/:job_id", userHandler.ApplyToJob)
		// 	jobs.GET("/applications", userHandler.GetUserJobApplications)
		// 	jobs.DELETE("/applications/:application_id", userHandler.DeleteJobApplication)
		// 	jobs.GET("/suggestions", userHandler.GetJobSearchSuggestions)
		// 	jobs.GET("/filters", userHandler.GetJobSearchFilters)
		// 	jobs.GET("/search", userHandler.SearchJobs)
		// 	jobs.GET("/locations", userHandler.GetJobSearchLocations)
		// }

		// //Job Categories
		// jobCategories := api.Group("/job-categories")
		// {
		// 	jobCategories.GET("/", userHandler.GetAllJobCategories)
		// 	jobCategories.GET("/:category_id/jobs", userHandler.GetJobsByCategory)
		// 	jobCategories.GET("/:category_id/subcategories", userHandler.GetJobSubCategories)
		// 	jobCategories.GET("/subcategories/:subcategory_id/jobs", userHandler.GetJobsBySubCategory)
		// 	jobCategories.GET("/filters", userHandler.GetJobCategoryFilters)
		// 	jobCategories.GET("/locations", userHandler.GetJobCategoryLocations)
		// 	jobCategories.GET("/search", userHandler.SearchJobsInCategory)
		// }

		// Shop offers
		api.GET("/shop-offers", offerHandle.GetShopOffers)

		// Post-login offer decision
		api.GET("/user/post-login-offer", offerHandle.PostLoginOffer)

		// Common routes
		api.GET("/banner", offerHandle.GetBanners)

		// Promotion Categories and Types
		promotion := api.Group("/promotions")
		{
			// Promotion Categories
			categories := promotion.Group("/categories")
			{
				categories.GET("/", promotionHandler.GetAllPromotionCategories)
				categories.GET("/:category_id", promotionHandler.GetPromotionCategoryByID)
			}

			// Promotion Types
			types := promotion.Group("/types")
			{
				types.GET("/", promotionHandler.GetAllPromotionTypes)
				types.GET("/category/:category_id", promotionHandler.GetPromotionTypesByCategoryID)
				types.GET("/:type_id", promotionHandler.GetPromotionTypeByID)
			}

			// Promotions (instances)
			promotion.POST("/", promotionHandler.CreatePromotion)
			promotion.GET("/", promotionHandler.GetAllPromotions)
			promotion.GET("/:promotion_id", promotionHandler.GetPromotionByID)
			promotion.DELETE("/:promotion_id", promotionHandler.DeletePromotion)
		}

		// Subscription payments
		subscription := api.Group("/subscriptions")
		{
			subscription.POST("/create-order", subscriptionPaymentHandler.CreateSubscriptionOrder)
			subscription.POST("/verify-payment", subscriptionPaymentHandler.VerifySubscriptionPayment)
			subscription.POST("/payment-failed", subscriptionPaymentHandler.HandlePaymentFailure)
			subscription.GET("/status", subscriptionHandler.GetSubscriptionStatus)
			subscription.POST("/start-trial", subscriptionHandler.StartTrial)
			subscription.GET("/plans", subscriptionHandler.GetPaidPlans)
			subscription.GET("/billing-history", subscriptionHandler.GetBillingHistory)
			subscription.GET("/invoices", invoiceHandler.ListMyInvoices)
			subscription.GET("/invoices/:invoice_id/download", invoiceHandler.DownloadInvoice)
		}
	}
}
