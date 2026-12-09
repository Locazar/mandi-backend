package interfaces

import (
	"context"

	repoInterfaces "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
)

type PosterNudgeSweepResult struct {
	Sent   int `json:"sent"`
	Errors int `json:"errors"`
}

type PosterNudgeUseCase interface {
	RunSweep(ctx context.Context) (PosterNudgeSweepResult, error)
	Stats(ctx context.Context) (repoInterfaces.PosterNudgeStats, error)
}
