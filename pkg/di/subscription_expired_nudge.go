package di

import (
	"github.com/rohit221990/mandi-backend/pkg/config"
	"github.com/rohit221990/mandi-backend/pkg/db"
	"github.com/rohit221990/mandi-backend/pkg/repository"
	"github.com/rohit221990/mandi-backend/pkg/service/cloud"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	"github.com/rohit221990/mandi-backend/pkg/usecase"
	usecaseinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// InitializeSubscriptionExpiredNudgeUseCase builds a
// SubscriptionExpiredNudgeUseCase independently of the main Wire graph —
// used by cmd/api/main.go's daily sweep ticker.
func InitializeSubscriptionExpiredNudgeUseCase(cfg config.Config) (usecaseinterfaces.SubscriptionExpiredNudgeUseCase, error) {
	gormDB, err := db.ConnectDatabase(cfg)
	if err != nil {
		return nil, err
	}

	cloudService, err := cloud.NewObjectStorageService(cfg)
	if err != nil {
		cloudService = nil
	}

	notificationRepo := repository.NewNotificationRepository(gormDB)
	notificationUC := usecase.NewNotificationUseCaseWithDB(notificationRepo, gormDB, cfg, cloudService)

	expiredNudgeRepo := repository.NewSubscriptionExpiredNudgeRepository(gormDB)
	return usecase.NewSubscriptionExpiredNudgeUseCase(expiredNudgeRepo, notificationUC, whatsapp.NewClient(cfg.WAPhoneNumberID, cfg.WAAccessToken).WithBusinessAccount(cfg.WABusinessAccountID)), nil
}
