package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/whatsapp"
	"gorm.io/gorm"
)

// Seller sign-up bot: when a shop owner answers a marketing template (e.g.
// salon_seller_invite) with YES, send them the seller app link, tell the team,
// and relay whatever they write next to the team member who helps them.
//
// Settings (.env):
//
//	WA_ONBOARDING_PHONE  WhatsApp number of the team member who helps new
//	                     sellers. Unset = leads only reach the admin panel.
//	                     Must not be the bot's own number.
//	WA_SELLER_APP_URL    Seller app link (default: Play Store).
const (
	// waOnboardingShopID marks a sign-up chat in wa_chats. It is not a shop.
	waOnboardingShopID   = "locazar_onboarding"
	waOnboardingShopName = "Locazar seller sign-up"

	waDefaultSellerAppURL = "https://play.google.com/store/apps/details?id=com.locazar.connect"

	waMsgOnboardingWelcome = "🙏 Thank you for your interest in Locazar!\n\n" +
		"*1.* Download the *Locazar Seller* app:\n%s\n\n" +
		"*2.* Register your shop and add your services, prices and photos.\n\n" +
		"Try it free for 1 month. If you like it, subscribe for ₹399/month. The decision is yours.\n\n" +
		"*Need help?* Reply here with your *shop name* and *area*, and our team will help you set it up. – Team Locazar"

	waMsgOnboardingDetailsAck = "Thank you! We've received your message. Our team will reply to you here. – Team Locazar"

	waMsgOnboardingAlreadySeller = "🙏 Your number is already registered with a shop on Locazar. " +
		"Open the *Locazar Seller* app to manage it:\n%s\n\n" +
		"Need help? Just type your question here. – Team Locazar"

	waMsgOnboardingTeamSwipe = "Please *swipe right on the shop owner's message* and reply, " +
		"so we know who to send your answer to."
)

// waYesWords are whole-message replies that count as YES.
var waYesWords = map[string]bool{
	"yes": true, "yess": true, "yes please": true, "ok yes": true, "yes ji": true,
	"haan": true, "han": true, "haa": true, "haan ji": true, "haanji": true, "ji haan": true, "ha ji": true,
	"हाँ": true, "हां": true, "जी हाँ": true, "जी हां": true, "हाँ जी": true, "हां जी": true,
}

// isYes reports whether the entire message is a YES, ignoring case,
// punctuation and emoji. "Yes, is it open today?" is not a sign-up.
func isYes(body string) bool {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) {
			if r >= 0xFE00 && r <= 0xFE0F { // emoji variation selectors
				return -1
			}
			return unicode.ToLower(r)
		}
		return ' '
	}, body)
	return waYesWords[strings.Join(strings.Fields(cleaned), " ")]
}

// handleOnboarding deals with messages that belong to seller sign-up. It
// returns false when the message is an ordinary customer/seller message, which
// then goes through the normal relay.
func (uc *waChatUseCase) handleOnboarding(ctx context.Context, from, name, body, waMsgID, quotedID string) (bool, error) {
	if extractShopID(body) != "" {
		return false, nil // enquiry to a shop
	}

	// A swipe-reply on a message we know belongs to that message's chat.
	if quotedID != "" {
		c, err := uc.repo.FindChatByOutboundMsgID(ctx, quotedID)
		switch {
		case err == nil && c.ShopID != waOnboardingShopID:
			return false, nil
		case err == nil && c.SellerPhone == from:
			return true, uc.onboardingTeamReply(ctx, c, body, waMsgID)
		case err == nil && c.CustomerPhone == from && !isYes(body):
			return true, uc.onboardingFollowUp(ctx, c, name, body, waMsgID)
		case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
			return false, err
		}
	}

	custChat, custErr := uc.repo.FindActiveChatByCustomerPhone(ctx, from)
	sellChat, sellErr := uc.repo.FindActiveChatBySellerPhone(ctx, from)
	for _, err := range []error{custErr, sellErr} {
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return false, err
		}
	}
	hasCust, hasSell := custErr == nil, sellErr == nil
	custAt := latest(custChat.LastCustomerMsgAt, custChat.LastSellerMsgAt)
	sellAt := latest(sellChat.LastCustomerMsgAt, sellChat.LastSellerMsgAt)

	// The team member wrote without swiping: never guess the recipient.
	if hasSell && sellChat.ShopID == waOnboardingShopID && !custAt.After(sellAt) {
		uc.sendSafe(from, waMsgOnboardingTeamSwipe)
		return true, nil
	}

	inOnboarding := hasCust && custChat.ShopID == waOnboardingShopID && !sellAt.After(custAt)

	if isYes(body) && from != uc.onboardingPhone {
		if inOnboarding {
			return true, uc.startOnboarding(ctx, from, name, body, waMsgID)
		}
		// "Yes" inside a live conversation answers that conversation.
		since := time.Now().Add(-waAmbiguityWindow)
		if !hasSell && !custAt.After(since) {
			return true, uc.startOnboarding(ctx, from, name, body, waMsgID)
		}
		return false, nil
	}

	if inOnboarding {
		return true, uc.onboardingFollowUp(ctx, custChat, name, body, waMsgID)
	}
	return false, nil
}

// startOnboarding answers YES with the app link and alerts the team.
func (uc *waChatUseCase) startOnboarding(ctx context.Context, from, name, body, waMsgID string) error {
	chat, err := uc.repo.FindActiveChat(ctx, from, waOnboardingShopID)
	isNew := errors.Is(err, gorm.ErrRecordNotFound)
	if isNew {
		chat = domain.WAChat{
			ID:            uuid.New().String(),
			CustomerPhone: from,
			ShopID:        waOnboardingShopID,
			ShopName:      waOnboardingShopName,
			SellerPhone:   uc.onboardingPhone,
			Status:        domain.WAChatStatusActive,
		}
		if err := uc.repo.CreateChat(ctx, chat); err != nil {
			return fmt.Errorf("create onboarding chat: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("find onboarding chat: %w", err)
	}

	welcome := fmt.Sprintf(waMsgOnboardingWelcome, uc.sellerAppURL)
	if s, sErr := uc.repo.FindShopByPhone(ctx, strip91(from)); sErr == nil && s.ID != "" {
		welcome = fmt.Sprintf(waMsgOnboardingAlreadySeller, uc.sellerAppURL)
	}
	outID, sendErr := uc.wa.SendTextWithID(from, welcome)
	if sendErr != nil {
		log.Printf("[wa_onboarding] welcome failed chat=%s: %v", chat.ID, sendErr)
	}

	// Alert the team once per lead, not on every repeated YES.
	alertID := ""
	if isNew {
		alertID = uc.sendToOnboardingTeam(chat, name, "Replied YES to the seller invitation.")
		uc.notifyAdminLead(chat, name)
	}
	uc.saveMessage(ctx, chat.ID, waMsgID, alertID, domain.WADirCustomerToSeller, body)
	if sendErr == nil {
		uc.saveMessage(ctx, chat.ID, "", outID, domain.WADirSellerToCustomer, welcome)
	}
	return sendErr
}

// onboardingFollowUp passes the owner's next messages to the team.
func (uc *waChatUseCase) onboardingFollowUp(ctx context.Context, chat domain.WAChat, name, body, waMsgID string) error {
	fromOwner := 0
	if msgs, err := uc.repo.GetMessages(ctx, chat.ID); err == nil {
		for _, m := range msgs {
			if m.Direction == domain.WADirCustomerToSeller && !isYes(m.Body) {
				fromOwner++
			}
		}
	}
	outID := uc.sendToOnboardingTeam(chat, name, body)
	uc.saveMessage(ctx, chat.ID, waMsgID, outID, domain.WADirCustomerToSeller, body)
	if outID == "" {
		uc.notifyAdminLead(chat, name) // nobody got it on WhatsApp
	}
	if fromOwner == 0 {
		uc.sendSafe(chat.CustomerPhone, waMsgOnboardingDetailsAck)
	}
	return nil
}

// onboardingTeamReply sends the team member's swipe-reply to the shop owner.
func (uc *waChatUseCase) onboardingTeamReply(ctx context.Context, chat domain.WAChat, body, waMsgID string) error {
	outID, err := uc.wa.SendTextWithID(chat.CustomerPhone, "*Team Locazar:*\n\n"+body)
	uc.saveMessage(ctx, chat.ID, waMsgID, outID, domain.WADirSellerToCustomer, body)
	if whatsapp.IsOutsideWindow(err) {
		uc.sendSafe(chat.SellerPhone, "We couldn't deliver your reply: the shop owner hasn't messaged in the last 24 hours. Please call them instead.")
	}
	return err
}

// sendToOnboardingTeam returns Meta's message ID, or "" if nothing was sent.
func (uc *waChatUseCase) sendToOnboardingTeam(chat domain.WAChat, name, text string) string {
	if chat.SellerPhone == "" {
		return ""
	}
	who := strings.TrimSpace(name)
	if who == "" {
		who = "Shop owner"
	}
	who = fmt.Sprintf("%s (+%s)", who, chat.CustomerPhone)
	outID, err := uc.wa.SendTextWithID(chat.SellerPhone, fmt.Sprintf(
		"🆕 *Seller sign-up* %s\nFrom: %s\n\n%s\n\n↩️ Swipe right on this message to reply.",
		chatRef(chat.ID), who, text))
	if whatsapp.IsOutsideWindow(err) && uc.sellerTemplate != "" {
		outID, err = uc.wa.SendTemplate(chat.SellerPhone, uc.sellerTemplate, uc.sellerTemplateLang,
			chat.ShopName, who, text)
	}
	if err != nil {
		log.Printf("[wa_onboarding] team alert failed chat=%s: %v", chat.ID, err)
		return ""
	}
	return outID
}

func (uc *waChatUseCase) notifyAdminLead(chat domain.WAChat, name string) {
	if name = strings.TrimSpace(name); name == "" {
		name = "A shop owner"
	}
	req := request.SendPushRequest{
		OwnerID:   "admin",
		OwnerType: "admin",
		Title:     "🆕 New seller lead on WhatsApp",
		Body:      fmt.Sprintf("%s wants to join Locazar. Open WhatsApp chats to see their message.", name),
		EventType: "wa_seller_lead",
		Data:      map[string]string{"chat_id": chat.ID},
	}
	if _, err := uc.notification.SendPushNotification(context.Background(), req); err != nil {
		log.Printf("[wa_onboarding] admin notify: %v", err)
	}
}
