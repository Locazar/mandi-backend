package di

import (
	"github.com/rohit221990/mandi-backend/pkg/config"
	"github.com/rohit221990/mandi-backend/pkg/db"
	"github.com/rohit221990/mandi-backend/pkg/repository"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	"github.com/rohit221990/mandi-backend/pkg/usecase"
	usecaseinterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// InitializePosterNudgeUseCase builds a PosterNudgeUseCase independently of
// the main Wire graph — used by cmd/poster-nudge/main.go.
func InitializePosterNudgeUseCase(cfg config.Config) (usecaseinterfaces.PosterNudgeUseCase, error) {
	gormDB, err := db.ConnectDatabase(cfg)
	if err != nil {
		return nil, err
	}

	waClient := whatsapp.NewClient(cfg.WAPhoneNumberID, cfg.WAAccessToken)
	posterNudgeRepo := repository.NewPosterNudgeRepository(gormDB)
	return usecase.NewPosterNudgeUseCase(posterNudgeRepo, waClient), nil
}
