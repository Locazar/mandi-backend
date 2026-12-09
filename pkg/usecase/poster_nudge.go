package usecase

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	repo "github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/utils"
)

func (uc *posterNudgeUseCase) Stats(ctx context.Context) (repo.PosterNudgeStats, error) {
	return uc.repo.Stats(ctx)
}

// posterNudgeRecipient is the internal admin number that receives a WhatsApp
// poster for every newly onboarded shop. Stored as E.164 without '+'.
const posterNudgeRecipient = "919636980448"

type posterNudgeUseCase struct {
	repo     repo.PosterNudgeRepository
	waClient *whatsapp.Client
}

func NewPosterNudgeUseCase(r repo.PosterNudgeRepository, wa *whatsapp.Client) interfaces.PosterNudgeUseCase {
	return &posterNudgeUseCase{repo: r, waClient: wa}
}

func (uc *posterNudgeUseCase) RunSweep(ctx context.Context) (interfaces.PosterNudgeSweepResult, error) {
	shops, err := uc.repo.EligibleShops(ctx)
	if err != nil {
		return interfaces.PosterNudgeSweepResult{}, fmt.Errorf("list eligible shops: %w", err)
	}

	var result interfaces.PosterNudgeSweepResult
	for _, shop := range shops {
		if err := uc.sendPoster(ctx, shop); err != nil {
			log.Printf("[poster_nudge] shop=%s error=%v", shop.ShopID, err)
			result.Errors++
			continue
		}
		if err := uc.repo.MarkSent(ctx, shop.ShopID); err != nil {
			log.Printf("[poster_nudge] mark_sent shop=%s error=%v", shop.ShopID, err)
		}
		result.Sent++
	}
	return result, nil
}

func (uc *posterNudgeUseCase) sendPoster(ctx context.Context, shop domain.PosterNudgeCandidate) error {
	if !uc.waClient.Enabled() {
		return fmt.Errorf("whatsapp client not configured")
	}

	msg := buildPosterMessage(shop)

	if strings.HasPrefix(shop.ShopImageURL, "http") {
		// Send the shop photo as the poster image with a promo caption.
		if err := uc.waClient.SendImage(posterNudgeRecipient, shop.ShopImageURL, msg); err != nil {
			// Image send failed — fall back to plain text so the notification
			// still arrives even if the photo URL is unreachable by Meta.
			log.Printf("[poster_nudge] image send failed for shop=%s, falling back to text: %v", shop.ShopID, err)
			return uc.waClient.SendText(posterNudgeRecipient, msg)
		}
		return nil
	}

	// No photo: send text message.
	return uc.waClient.SendText(posterNudgeRecipient, msg)
}

func buildPosterMessage(shop domain.PosterNudgeCandidate) string {
	shopURL := utils.ShopSiteOrigin + "/shop/" + utils.ShopSlug(shop.ShopName, shop.City)

	dept := shop.DepartmentName
	if dept == "" {
		dept = "General Store"
	}

	phone := shop.Phone
	if phone == "" {
		phone = "—"
	}

	lines := []string{
		"🏪 *नई दुकान Locazar पर!*",
		"",
		"🏷️ *" + shop.ShopName + "*",
	}
	if shop.City != "" {
		lines = append(lines, "📍 "+shop.City)
	}
	lines = append(lines,
		"📞 "+phone,
		"🛒 "+dept,
		"",
		"✨ _अब हमारी दुकान आपके मोबाइल पर!_",
		"India's hyperlocal marketplace · locazar.in",
		"",
		"🔗 "+shopURL,
	)
	return strings.Join(lines, "\n")
}
