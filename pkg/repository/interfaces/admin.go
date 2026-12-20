package interfaces

import (
	"context"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
)

type AdminRepository interface {
	FindAdminByEmail(ctx context.Context, email string) (domain.Admin, error)
	FindAdminByPhone(ctx context.Context, userName string) (domain.Admin, error)
	FindAdminWithShopVerificationByPhone(ctx context.Context, phone string) (domain.Admin, domain.ShopVerification, error)
	GetAdminByID(ctx context.Context, adminID string) (domain.Admin, error)
	SaveAdmin(ctx context.Context, admin domain.Admin) (domain.Admin, error)
	UpdateSellerProductLimit(ctx context.Context, adminID string, limit int) error

	FindAllUser(ctx context.Context, pagination request.Pagination) (users []response.User, err error)

	CreateFullSalesReport(ctc context.Context, reqData request.SalesReport) (salesReport []response.SalesReport, err error)

	//stock side
	FindStockBySKU(ctx context.Context, sku string) (stock response.Stock, err error)
	VerifyShop(ctx context.Context, shopVerification request.ShopVerification, verified bool, live bool) error
	// SubmitShopForReview is the seller-facing counterpart to VerifyShop: it
	// records the seller's self-reported document flags and moves the shop
	// into under_review, without touching shop_verification_status (only an
	// admin decision — ApproveShop/RejectShop — can set that).
	SubmitShopForReview(ctx context.Context, shopVerification request.ShopVerification) error
	// ApproveShop/RejectShop are the admin's explicit go-live decision. They
	// are the only writers of shop_status = active/rejected.
	ApproveShop(ctx context.Context, shopID string) error
	RejectShop(ctx context.Context, shopID, remark string) error
	// Advertisement Management
	CreateAdvertisement(ctx context.Context, ad domain.Advertisement) (domain.Advertisement, error)
	GetAllAdvertisements(ctx context.Context, pagination request.Pagination, filter domain.AdvertisementFilter) (ads []domain.Advertisement, err error)
	GetAdvertisementByID(ctx context.Context, advertisementID string) (domain.Advertisement, error)
	GetActiveAdvertisements(ctx context.Context) ([]domain.Advertisement, error)
	GetActiveAdvertisementsFiltered(ctx context.Context, filter domain.AdvertisementFilter) ([]domain.Advertisement, error)
	UpdateAdvertisement(ctx context.Context, ad domain.Advertisement) (domain.Advertisement, error)
	DeleteAdvertisement(ctx context.Context, advertisementID string) error

	// Advertisement Requests (seller-raised)
	CreateAdvertisementRequest(ctx context.Context, req domain.AdvertisementRequest) (domain.AdvertisementRequest, error)
	GetAllAdvertisementRequests(ctx context.Context, pagination request.Pagination, adminID string) ([]domain.AdvertisementRequest, error)
	GetAdvertisementRequestByID(ctx context.Context, requestID string) (domain.AdvertisementRequest, error)
	UpdateAdvertisementRequest(ctx context.Context, req domain.AdvertisementRequest) (domain.AdvertisementRequest, error)
	DeleteAdvertisementRequest(ctx context.Context, requestID string) error
	SetAdvertisementRequestPaymentOrder(ctx context.Context, requestID, orderID string) error
	GetAdvertisementRequestByPaymentOrderID(ctx context.Context, orderID string) (domain.AdvertisementRequest, error)
	MarkAdvertisementRequestPaid(ctx context.Context, requestID, paymentID string) error
	MarkAdvertisementRequestPaymentFailed(ctx context.Context, requestID string) error

	// Advertisement pricing configuration (admin-managed)
	ListAdvertisementPlans(ctx context.Context, activeOnly bool) ([]domain.AdvertisementPlanConfig, error)
	GetAdvertisementPlanByKey(ctx context.Context, planKey string) (domain.AdvertisementPlanConfig, error)
	CreateAdvertisementPlan(ctx context.Context, plan domain.AdvertisementPlanConfig) (domain.AdvertisementPlanConfig, error)
	UpdateAdvertisementPlan(ctx context.Context, plan domain.AdvertisementPlanConfig) (domain.AdvertisementPlanConfig, error)
	DeleteAdvertisementPlan(ctx context.Context, planID string) error
	GetAdvertisementPricingConfig(ctx context.Context) (domain.AdvertisementPricingConfig, error)
	UpdateAdvertisementPricingConfig(ctx context.Context, cfg domain.AdvertisementPricingConfig) (domain.AdvertisementPricingConfig, error)

	// Feature flags
	ListFeatureFlags(ctx context.Context) ([]domain.FeatureFlag, error)
	CreateFeatureFlag(ctx context.Context, flag domain.FeatureFlag) (domain.FeatureFlag, error)
	UpdateFeatureFlag(ctx context.Context, flag domain.FeatureFlag) (domain.FeatureFlag, error)
	DeleteFeatureFlag(ctx context.Context, flagID string) error

	// App configs
	ListAppConfigs(ctx context.Context) ([]domain.AppConfig, error)
	GetAppConfigByKey(ctx context.Context, configKey string) (domain.AppConfig, error)
	CreateAppConfig(ctx context.Context, cfg domain.AppConfig) (domain.AppConfig, error)
	UpdateAppConfig(ctx context.Context, cfg domain.AppConfig) (domain.AppConfig, error)
	DeleteAppConfig(ctx context.Context, configID string) error

	// Help center (contact settings + FAQs)
	GetHelpSettings(ctx context.Context) (domain.HelpSettings, error)
	UpsertHelpSettings(ctx context.Context, settings domain.HelpSettings) (domain.HelpSettings, error)
	ListHelpFAQs(ctx context.Context) ([]domain.HelpFAQ, error)
	ListActiveHelpFAQs(ctx context.Context) ([]domain.HelpFAQ, error)
	CreateHelpFAQ(ctx context.Context, faq domain.HelpFAQ) (domain.HelpFAQ, error)
	UpdateHelpFAQ(ctx context.Context, faq domain.HelpFAQ) (domain.HelpFAQ, error)
	DeleteHelpFAQ(ctx context.Context, faqID string) error

	// Subscription plans (admin panel)
	ListSubscriptionPlans(ctx context.Context) ([]domain.SubscriptionPlan, error)
	CreateSubscriptionPlan(ctx context.Context, plan domain.SubscriptionPlan) (domain.SubscriptionPlan, error)
	UpdateSubscriptionPlan(ctx context.Context, plan domain.SubscriptionPlan) (domain.SubscriptionPlan, error)
	DeleteSubscriptionPlan(ctx context.Context, planID string) error

	//Shop Details
	CreateShop(ctx context.Context, shop domain.ShopDetails) (domain.ShopDetails, error)
	GetAllShops(ctx context.Context, pagination request.Pagination) (shops []domain.ShopDetails, err error)
	SearchShops(ctx context.Context, filter request.ShopSearch) ([]domain.ShopDetails, error)
	GetShopConflicts(ctx context.Context, radiusMeters float64) ([]domain.ShopConflict, error)
	GetShopByID(ctx context.Context, shopID string) (shop domain.ShopDetails, err error)
	// ResourceOwners returns the admin ids that own a shop-scoped record, and
	// whether the record exists.
	ResourceOwners(ctx context.Context, kind domain.OwnedResource, id string) (owners []string, exists bool, err error)
	UpdateShop(ctx context.Context, shop map[string]interface{}, shopId string) (map[string]interface{}, error)
	GetShopByOwnerID(ctx context.Context, ownerID string) (shop domain.ShopDetails, err error)
	SendNotificationToUser(ctx context.Context, userID string, message string) error
	UploadAdminProfileImage(ctx context.Context, adminID string, imagePath string, shopId string) (string, error)
	UploadShopDocument(ctx context.Context, shopID string, documentType string, documentValue string) error
	VerifyBusinessPAN(ctx context.Context, shopID string, panNumber string) error
	SavePANImages(ctx context.Context, shopID string, frontURL string, backURL string) error
	UploadAddress(ctx context.Context, adminId string, address request.AddressRequest) error
	UploadAdminDocumentOtpSend(ctx context.Context, adminID string, documentType string, documentValue string) error

	GetVerificationStatus(ctx context.Context, adminId string) (domain.Admin, domain.ShopVerification, error)
	GetShopProfileImageById(ctx context.Context, shopId string) (string, error)
	DeleteRefreshSessionByUserID(ctx context.Context, adminId string) error
	GetShopSocialDetails(ctx context.Context, shopID string) ([]domain.ShopSocial, error)
	GetDashboardStats(ctx context.Context) (domain.DashboardStats, error)
	GetDashboardGrowth(ctx context.Context, days int) ([]domain.DashboardGrowthDay, error)

	// Shop phone number change (OTP-gated — see AdminUseCase.SendShopPhoneChangeOtp
	// / VerifyShopPhoneChangeOtp). Deliberately separate from UpdateShop's
	// generic column whitelist, which excludes phone for this reason.
	UpdateAdminMobile(ctx context.Context, adminID, phone string) error
	UpdateShopPhoneByAdminID(ctx context.Context, adminID, phone string) error

	// Roles & permissions (custom roles + per-role permission set).
	CreateRole(ctx context.Context, role domain.Role, permissions []domain.RolePermissionGrant) (domain.Role, error)
	ListRoles(ctx context.Context) ([]domain.Role, error)
	GetRoleByID(ctx context.Context, roleID string) (domain.Role, error)
	GetRoleByName(ctx context.Context, name string) (domain.Role, error)
	UpdateRole(ctx context.Context, roleID string, label *string, permissions *[]domain.RolePermissionGrant) (domain.Role, error)
	DeleteRole(ctx context.Context, roleID string) error
	CountAdminsWithRole(ctx context.Context, roleName string) (int64, error)

	// Subscription GST configuration (admin-managed rate; see also
	// SubscriptionRepository.GetGSTRateBasisPoints, which reads the same
	// singleton row at charge time).
	GetSubscriptionGSTConfig(ctx context.Context) (domain.SubscriptionGSTConfig, error)
	UpdateSubscriptionGSTConfig(ctx context.Context, cfg domain.SubscriptionGSTConfig) (domain.SubscriptionGSTConfig, error)

	// Sales Executive referral program: attaches a shop to the platform
	// user (Sales Executive) whose referral coupon ID the seller entered
	// during onboarding.
	FindAdminByReferralCouponID(ctx context.Context, referralCouponID string) (domain.Admin, error)
	CreateShopReferral(ctx context.Context, referral domain.ShopReferral) (domain.ShopReferral, error)
	GetShopReferralByID(ctx context.Context, referralID string) (domain.ShopReferral, error)
	GetShopReferralByShopID(ctx context.Context, shopID string) (domain.ShopReferral, error)
	ListShopReferrals(ctx context.Context, pagination request.Pagination) ([]domain.ShopReferral, error)
	ListShopReferralsByPlatformUser(ctx context.Context, platformUserID string, pagination request.Pagination) ([]domain.ShopReferral, error)
	// CountShopReferralsByPlatformUser is used to block deleting a Sales
	// Executive who still has shops attached — see AdminUseCase.DeleteAdmin
	// equivalent in platformUserUseCase.
	CountShopReferralsByPlatformUser(ctx context.Context, platformUserID string) (int64, error)
	UpdateShopReferral(ctx context.Context, referralID string, updates map[string]interface{}) error
	DeleteShopReferral(ctx context.Context, referralID string) error

	// Category requests: a seller asking for a department/category that
	// isn't in the existing list (seller-app "More" section), reviewed by
	// a platform user from admin-portal.
	CreateCategoryRequest(ctx context.Context, req domain.CategoryRequest) (domain.CategoryRequest, error)
	ListCategoryRequests(ctx context.Context, status string, pagination request.Pagination) ([]domain.CategoryRequest, error)
	ListCategoryRequestsByAdmin(ctx context.Context, adminID string, pagination request.Pagination) ([]domain.CategoryRequest, error)
	GetCategoryRequestByID(ctx context.Context, id string) (domain.CategoryRequest, error)
	UpdateCategoryRequestStatus(ctx context.Context, id string, status domain.CategoryRequestStatus, adminResponse string) error

	// Store discount — seller-controlled per-shop discount badge.
	GetStoreDiscount(ctx context.Context, shopID string) (domain.StoreDiscount, bool, error)
	UpsertStoreDiscount(ctx context.Context, d domain.StoreDiscount) (domain.StoreDiscount, error)
	DeleteStoreDiscount(ctx context.Context, shopID string) error

	// Promotion–product assignment — seller applies one of their promotions to a product.
	GetPromotionProductByProductItemID(ctx context.Context, productItemID string) (domain.PromotionProduct, bool, error)
	ApplyPromotionToProduct(ctx context.Context, pp domain.PromotionProduct) error
	RemovePromotionFromProduct(ctx context.Context, productItemID string) error
	VerifyProductBelongsToShop(ctx context.Context, productItemID, shopID string) (bool, error)
	VerifyPromotionBelongsToShop(ctx context.Context, promotionID, shopID string) (bool, error)

	// Shop subscriptions (admin panel view + grant).
	// GetShopSubscriptions returns every shop joined with its most recent
	// subscription row. status filters to "active", "expired", "none" or "" for all.
	GetShopSubscriptions(ctx context.Context, status string, limit, offset int) ([]domain.ShopSubscriptionSummary, int64, error)
	// GrantShopSubscription deactivates any existing active subscription for
	// the shop's owner and creates a new one. If planID is empty the Free Trial
	// plan is used. If days is 0 the plan's default duration is used.
	GrantShopSubscription(ctx context.Context, shopID, planID string, days int) (domain.UserSubscription, error)
}
