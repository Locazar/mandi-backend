//go:build wireinject
// +build wireinject

package di

import (
	"time"

	"database/sql"

	"github.com/google/wire"
	"gorm.io/gorm"

	http "github.com/rohit221990/mandi-backend/pkg/api"
	"github.com/rohit221990/mandi-backend/pkg/api/handler"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/api/middleware"
	"github.com/rohit221990/mandi-backend/pkg/config"
	"github.com/rohit221990/mandi-backend/pkg/db"
	"github.com/rohit221990/mandi-backend/pkg/repository"
	aiservice "github.com/rohit221990/mandi-backend/pkg/service/ai"
	"github.com/rohit221990/mandi-backend/pkg/service/alert_engine"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingaccess"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingphotos"
	"github.com/rohit221990/mandi-backend/pkg/service/tablebooking"
	"github.com/rohit221990/mandi-backend/pkg/service/servicetypes"
	"github.com/rohit221990/mandi-backend/pkg/service/walkincheckin"
	"github.com/rohit221990/mandi-backend/pkg/service/cloud"
	"github.com/rohit221990/mandi-backend/pkg/service/crypto"
	elasticsearch "github.com/rohit221990/mandi-backend/pkg/service/elasticsearch"
	"github.com/rohit221990/mandi-backend/pkg/service/graphics"
	invoicesvc "github.com/rohit221990/mandi-backend/pkg/service/invoice"
	"github.com/rohit221990/mandi-backend/pkg/service/otp"
	"github.com/rohit221990/mandi-backend/pkg/service/sms"
	"github.com/rohit221990/mandi-backend/pkg/service/token"
	"github.com/rohit221990/mandi-backend/pkg/usecase"
)

func provideElasticURL(cfg config.Config) string {
	return cfg.ElasticsearchURL
}

// provideQRCodeHandler wires the QR handler with the public origin from config.
// A dedicated provider (vs. a bare string) avoids ambiguity with other
// string-returning providers in the graph.
func provideQRCodeHandler(uc *usecase.QRCodeUseCase, cfg config.Config) *handler.QRCodeHandler {
	return handler.NewQRCodeHandler(uc, cfg.PublicBaseURL, cfg.QRRedirectBaseURL)
}

func provideSQLDB(gormDB *gorm.DB) (*sql.DB, error) {
	return gormDB.DB()
}

func provideTwoFactorSMSService(cfg config.Config) *sms.TwoFactorSMSService {
	return sms.NewTwoFactorSMSService(cfg.TwoFactorAPIKey)
}

func provideAIServiceClient(cfg config.Config) *aiservice.Client {
	return aiservice.NewClient(cfg.AIServiceURL)
}

func provideCryptoService(cfg config.Config) (*crypto.Service, error) {
	keys, err := crypto.ParseKeyring(cfg.PIIEncryptionKeys)
	if err != nil {
		return nil, err
	}
	return crypto.NewService(keys, cfg.PIIEncryptionActiveKey)
}

// provideSkipOTPValidation and provideSkipOTPValidationVariadic exist solely so
// Wire can resolve the plain-bool and variadic-bool skipOTPValidation
// parameters on NewAdminUseCase/NewMobileAuthUseCase and NewAuthUseCase
// respectively. Both read the same cfg.SkipOTPValidation value; this is not a
// behaviour change, only a name Wire's provider graph can attach to. Wire
// treats a trailing `...bool` parameter as requiring a []bool provider.
// provideMobileOTPService builds the OTP service with the configured validity
// window (OTP_EXPIRY_SECONDS), falling back to the package default when unset.
func provideMobileOTPService(cfg config.Config) *otp.MobileOTPService {
	return otp.NewMobileOTPService(time.Duration(cfg.OTPExpirySeconds) * time.Second)
}

func provideSkipOTPValidation(cfg config.Config) bool {
	return cfg.SkipOTPValidation
}

func provideSkipOTPValidationVariadic(cfg config.Config) []bool {
	return []bool{cfg.SkipOTPValidation}
}

func provideAlertRuleRegistry() *alert_engine.RuleRegistry {
	// All seller-facing alerts are now driven entirely by Alert Templates managed
	// in the admin portal. The three hardcoded rules (MissingShopPhotoRule,
	// NoProductsRule, ShopNotVerifiedRule) have been replaced by seeded DB
	// templates (keys: missing_shop_photo, no_products_added, shop_not_verified)
	// so that content, frequency, and on/off can be controlled without a deploy.
	return alert_engine.NewRuleRegistry()
}

func InitializeApi(cfg config.Config) (*http.ServerHTTP, error) {

	wire.Build(db.ConnectDatabase,
		//external
		token.NewTokenService,
		otp.NewOtpAuth,
		cloud.NewObjectStorageService,

		// elasticsearch
		elasticsearch.NewElasticService,
		provideElasticURL,

		// ai service
		provideAIServiceClient,

		// graphics
		graphics.NewGraphicsService,

		// invoice PDF rendering
		invoicesvc.NewPDFRenderer,

		// PII field encryption
		provideCryptoService,

		// alert engine
		provideAlertRuleRegistry,

		// shared config-derived values Wire cannot infer automatically
		provideSkipOTPValidation,
		provideSkipOTPValidationVariadic,

		// middleware
		middleware.NewMiddleware,

		// repository — all constructors return interface directly, no Bind needed
		repository.NewAuthRepository,
		repository.NewPaymentRepository,
		repository.NewAdminRepository,
		repository.NewUserRepository,
		repository.NewCartRepository,
		repository.NewProductRepository,
		repository.NewOrderRepository,
		repository.NewCouponRepository,
		repository.NewOfferRepository,
		repository.NewStockRepository,
		repository.NewBrandDatabaseRepository,
		repository.NewPromotionRepository,
		repository.NewShopTimeRepository,
		repository.NewBannerRepository,
		repository.NewFcmTokenRepository,
		repository.NewSubscriptionRepository,
		repository.NewSearchRepository,
		repository.NewNotificationRepository,
		repository.NewAlertRepository,
		repository.NewPlatformUserRepository,
		repository.NewInvoiceRepository,
		repository.NewShopUpdateRepository,
		repository.NewLanguageRepository,
		repository.NewQRCodeRepository,
		repository.NewOnboardingNudgeRepository,
		repository.NewVerificationNotificationRepository,
		repository.NewCustomerNudgeRepository,
		repository.NewRewardRepository,
		repository.NewDistrictNudgeRepository,
		repository.NewSubscriptionExpiryNudgeRepository,
		repository.NewSubscriptionExpiredNudgeRepository,
		repository.NewLeadRequestRepository,

		// booking & appointment system (additive, isolated)
		repository.NewBookingConfigRepository,
		repository.NewBookingServiceRepository,
		repository.NewBookingRepository,

		//usecase — constructors that return interface directly need no Bind;
		//          constructors that return *concrete need Bind
		usecase.NewAuthUseCase,
		provideMobileOTPService,
		usecase.NewAdminUseCase,
		usecase.NewUserUseCase,
		usecase.NewCartUseCase,
		usecase.NewPaymentUseCase,
		usecase.NewProductUseCase,
		usecase.NewOrderUseCase,
		usecase.NewCouponUseCase,
		usecase.NewOfferUseCase,
		usecase.NewStockUseCase,
		usecase.NewBrandUseCase,
		usecase.NewNotificationUseCase,
		usecase.NewPromotionUseCase,
		usecase.NewShopTimeUseCase,
		usecase.NewFcmTokenUseCase,
		usecase.NewSubscriptionPaymentUseCase,
		usecase.NewSubscriptionUseCase,
		usecase.NewSearchUseCase,
		usecase.NewAlertUseCase,
		usecase.NewAlertTemplateUseCase,
		usecase.NewBannerUseCase,
		usecase.NewPlatformUserUseCase,
		usecase.NewInvoiceUseCase,
		usecase.NewShopUpdateUseCase,
		usecase.NewLanguageUseCase,
		usecase.NewQRCodeUseCase,
		usecase.NewOnboardingNudgeUseCase,
		usecase.NewCustomerNudgeUseCase,
		usecase.NewRewardUseCase,
		usecase.NewSubscriptionExpiryNudgeUseCase,
		usecase.NewSubscriptionExpiredNudgeUseCase,
		usecase.NewLeadRequestUseCase,

		// booking & appointment system
		bookingaccess.New,
		bookingphotos.New,
		tablebooking.New,
		usecase.NewBookingConfigUseCaseWithAccess,
		usecase.NewBookingAdminUseCase,
		usecase.NewBookingUseCase,

		// handler
		handler.NewAdminHandler,
		handler.NewUserHandler,
		wire.Bind(new(interfaces.UserHandler), new(*handler.UserHandler)),
		handler.NewCartHandler,
		handler.NewPaymentHandler,
		handler.NewProductHandler,
		handler.NewOrderHandler,
		handler.NewCouponHandler,
		handler.NewOfferHandler,
		handler.NewStockHandler,
		handler.NewBrandHandler,
		handler.NewNotificationHandler,
		wire.Bind(new(interfaces.NotificationHandler), new(*handler.NotificationHandler)),
		handler.NewPromotionHandler,
		wire.Bind(new(interfaces.PromotionHandler), new(*handler.PromotionHandler)),
		handler.NewFcmTokenHandler,
		wire.Bind(new(interfaces.FcmTokenHandler), new(*handler.FcmTokenHandler)),
		handler.NewSubscriptionPaymentHandler,
		handler.NewSubscriptionHandler,
		handler.NewSearchHandler,
		handler.NewAlertHandler,
		wire.Bind(new(interfaces.AlertHandler), new(*handler.AlertHandler)),
		handler.NewAlertTemplateHandler,
		wire.Bind(new(interfaces.AlertTemplateHandler), new(*handler.AlertTemplateHandler)),
		handler.NewUIHandler,
		handler.NewBannerUserHandler,
		wire.Bind(new(interfaces.BannerUserHandler), new(*handler.BannerUserHandler)),
		handler.NewSellerGuideHandler,
		wire.Bind(new(interfaces.SellerGuideHandler), new(*handler.SellerGuideHandler)),
		handler.NewOnboardingNudgeHandler,
		handler.NewCustomerNudgeHandler,
		handler.NewDistrictNudgeHandler,
		handler.NewSubscriptionExpiryNudgeHandler,
		handler.NewSubscriptionExpiredNudgeHandler,
		handler.NewJobHandler,
		usecase.NewJobService,
		handler.NewJobCategoryHandler,
		usecase.NewJobCategoryService,
		wire.Bind(new(handler.JobCategoryService), new(*usecase.JobCategoryService)),
		handler.NewPlatformUserHandler,
		handler.NewShopUpdateHandler,
		handler.NewLanguageHandler,
		provideQRCodeHandler,
		handler.NewRewardHandler,

		// mobile OTP auth (seller signup)
		provideSQLDB,
		provideTwoFactorSMSService,
		repository.NewMobileAuthRepository,
		usecase.NewMobileAuthUseCase,
		handler.NewHandler,
		wire.Bind(new(interfaces.OTPAuthRequestHandler), new(*handler.Handler)),
		// ai service proxy
		handler.NewAIHandler,

		handler.NewInvoiceHandler,
		handler.NewLeadRequestHandler,

		// booking & appointment system
		handler.NewBookingPublicHandler,
		handler.NewBookingSellerHandler,
		handler.NewBookingPlatformAdminHandler,
		handler.NewEnquiryModeAdminHandler,
		handler.NewTableBookingHandler,
		walkincheckin.New,
		handler.NewWalkInCheckinHandler,
		handler.NewWalkInStaffHandler,
		servicetypes.New,
		handler.NewServiceTypeHandler,

		http.NewServerHTTP,
	)

	return &http.ServerHTTP{}, nil
}
