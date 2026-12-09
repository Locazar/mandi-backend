// Command poster-nudge sends a WhatsApp poster to the Locazar team (9636980448)
// for every shop that became active 24–48 hours ago and hasn't been notified yet.
//
// The message includes the shop's photo (if available), name, city, phone,
// department, and a Locazar promotional message.
//
// Meant to run on a daily Cloud Scheduler — same pattern as cmd/onboarding-nudges.
// A sent ledger (shop_poster_nudge_sents) prevents duplicate sends.
//
// Usage (reads the same env/.env as the API):
//
//	go run ./cmd/poster-nudge
package main

import (
	"context"
	"log"

	"github.com/rohit221990/mandi-backend/pkg/config"
	"github.com/rohit221990/mandi-backend/pkg/di"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatal("load config: ", err)
	}

	uc, err := di.InitializePosterNudgeUseCase(cfg)
	if err != nil {
		log.Fatal("initialize poster nudge: ", err)
	}

	result, err := uc.RunSweep(context.Background())
	if err != nil {
		log.Fatal("sweep failed: ", err)
	}

	log.Printf("poster-nudge: sent=%d errors=%d", result.Sent, result.Errors)
}
