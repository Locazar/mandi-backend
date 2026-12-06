package usecase

import (
	"context"
	"fmt"

	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

type callRequestUseCase struct {
	notification interfaces.NotificationUseCase
}

func NewCallRequestUseCase(n interfaces.NotificationUseCase) interfaces.CallRequestUseCase {
	return &callRequestUseCase{notification: n}
}

func (uc *callRequestUseCase) Submit(ctx context.Context, shopID, shopName, customerName, customerPhone, preferredTime string) (bool, error) {
	timeLabel := map[string]string{
		"now":        "as soon as possible",
		"later_today": "later today",
		"tomorrow":   "tomorrow",
	}[preferredTime]
	if timeLabel == "" {
		timeLabel = "soon"
	}

	body := fmt.Sprintf("%s wants you to call them back · +91 %s · %s", customerName, customerPhone, timeLabel)
	if len(body) > 200 {
		body = body[:197] + "…"
	}

	pushReq := request.SendPushRequest{
		OwnerID:   shopID,
		OwnerType: "seller",
		Title:     "📞 Callback Request",
		Body:      body,
		EventType: "callback_request",
		Data: map[string]string{
			"type":           "callback_request",
			"shop_id":        shopID,
			"customer_name":  customerName,
			"customer_phone": customerPhone,
			"preferred_time": preferredTime,
		},
	}

	// Use Background context so the push completes even if the HTTP request is gone.
	return uc.notification.SendPushNotification(context.Background(), pushReq)
}
