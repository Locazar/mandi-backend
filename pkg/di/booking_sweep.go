package di

import (
	"github.com/rohit221990/mandi-backend/pkg/config"
	"github.com/rohit221990/mandi-backend/pkg/db"
	"github.com/rohit221990/mandi-backend/pkg/repository"
	"github.com/rohit221990/mandi-backend/pkg/service/cloud"
	"github.com/rohit221990/mandi-backend/pkg/usecase"
	usecaseinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// InitializeBookingUseCase builds a BookingUseCase independently of the main
// Wire graph, for the in-process booking sweep ticker in cmd/api. It shares the
// singleton database pool, so it opens no extra connections.
func InitializeBookingUseCase(cfg config.Config) (usecaseinterfaces.BookingUseCase, error) {
	gormDB, err := db.ConnectDatabase(cfg)
	if err != nil {
		return nil, err
	}
	cloudService, err := cloud.NewObjectStorageService(cfg)
	if err != nil {
		cloudService = nil
	}
	notificationUC := usecase.NewNotificationUseCaseWithDB(repository.NewNotificationRepository(gormDB), gormDB, cfg, cloudService)
	return usecase.NewBookingUseCase(
		repository.NewBookingRepository(gormDB),
		repository.NewBookingServiceRepository(gormDB),
		usecase.NewBookingConfigUseCase(repository.NewBookingConfigRepository(gormDB)),
		notificationUC,
	), nil
}
