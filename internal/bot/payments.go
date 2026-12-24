package bot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/telegram"
)

// Premium by card transfer. The learner picks a tariff, gets our card, sends
// the receipt here; an admin confirms it in the panel, and the panel's API
// answers the learner through Notifier.

const (
	maxReceiptBytes = 10 << 20
	// How long a request without a receipt still answers the learner's
	// ordinary messages.
	receiptReminderFor = 48 * time.Hour
)

type planLister interface {
	ListPlans(ctx context.Context, activeOnly bool) ([]domain.Plan, error)
}

// SellByCard turns the selling on; it still waits for an admin to set the card.
func (b *Bot) SellByCard(cards domain.CardPaymentRepository, plans planLister, adminURL string) {
	b.cards, b.plans, b.adminURL = cards, plans, adminURL
}

// card is the card to pay to, nil while nothing is on sale.
func (b *Bot) card(ctx context.Context) *domain.PaymentCard {
	if b.cards == nil {
		return nil
	}
	c, err := b.cards.Card(ctx)
	if err != nil {
		b.log.Error("bot: loading the card failed", err)
		return nil
	}
	return c
}

// premiumStart reads /start premium[_plan][_source], as in
// t.me/avtofast_bot?start=premium_instagram.
func premiumStart(text string) (rest string, ok bool) {
	parts := strings.Fields(text)
	if len(parts) < 2 {
		return "", false
	}
	rest, ok = strings.CutPrefix(strings.ToLower(parts[1]), "premium")
	if !ok || (rest != "" && rest[0] != '_') {
		return "", false
	}
	return strings.TrimPrefix(rest, "_"), true
}

func (b *Bot) startPremium(ctx context.Context, chatID, userID int64, lang, rest string) error {
	plans, err := b.onSale(ctx)
	if err != nil {
		return err
	}
	for _, p := range plans {
		if rest == p.Code || strings.HasPrefix(rest, p.Code+"_") {
			return b.requestCard(ctx, chatID, userID, p, lang)
		}
	}
	return b.offerPremium(ctx, chatID, lang)
}

func (b *Bot) onSale(ctx context.Context) ([]domain.Plan, error) {
	all, err := b.plans.ListPlans(ctx, true)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, p := range all {
		if p.PriceUZS > 0 {
			out = append(out, p)
		}
	}
	return out, nil
}

func (b *Bot) offerPremium(ctx context.Context, chatID int64, lang string) error {
	if b.card(ctx) == nil {
		return b.tg.SendMessage(ctx, chatID, tr(lang, "pay_soon"), nil)
	}
	plans, err := b.onSale(ctx)
	if err != nil {
		return err
	}
	var rows [][]telegram.InlineButton
	for _, p := range plans {
		label := tr(lang, "pay_plan", p.DurationDays, money(p.PriceUZS))
		if p.Highlight {
			label = "⭐ " + label
		}
		rows = append(rows, []telegram.InlineButton{{Text: label, CallbackData: fmt.Sprintf("pay:%d", p.ID)}})
	}
	return b.tg.SendMessage(ctx, chatID, tr(lang, "pay_offer"), &telegram.InlineKeyboard{InlineKeyboard: rows})
}

// onPay handles the buttons: "menu", "card" or a plan's id.
func (b *Bot) onPay(ctx context.Context, chatID, userID int64, what, lang string) error {
	if b.cards == nil || what == "menu" {
		return b.offerPremium(ctx, chatID, lang)
	}
	plans, err := b.onSale(ctx)
	if err != nil {
		return err
	}
	if what == "card" {
		latest, err := b.cards.Latest(ctx, userID)
		if err != nil {
			return err
		}
		if latest != nil && latest.Status == domain.CardWaiting {
			return b.sendCard(ctx, chatID, latest, lang)
		}
	}
	for _, p := range plans {
		if strconv.FormatInt(p.ID, 10) == what {
			return b.requestCard(ctx, chatID, userID, p, lang)
		}
	}
	// A tariff that is no longer sold: show the ones that are.
	return b.offerPremium(ctx, chatID, lang)
}

func (b *Bot) requestCard(ctx context.Context, chatID, userID int64, plan domain.Plan, lang string) error {
	if b.card(ctx) == nil {
		return b.tg.SendMessage(ctx, chatID, tr(lang, "pay_soon"), nil)
	}
	p, err := b.cards.Request(ctx, userID, plan)
	if errors.Is(err, domain.ErrReceiptInReview) {
		return b.tg.SendMessage(ctx, chatID, tr(lang, "pay_in_review"), nil)
	}
	if err != nil {
		return err
	}
	return b.sendCard(ctx, chatID, p, lang)
}

func (b *Bot) sendCard(ctx context.Context, chatID int64, p *domain.CardPayment, lang string) error {
	card := b.card(ctx)
	if card == nil {
		return b.tg.SendMessage(ctx, chatID, tr(lang, "pay_soon"), nil)
	}
	price := money(p.AmountUZS)
	text := tr(lang, "pay_card", p.DurationDays, price, groupDigits(card.Number), html.EscapeString(card.Holder), price)
	return b.tg.SendMessage(ctx, chatID, text, &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{
		{{Text: tr(lang, "pay_copy"), CopyText: &telegram.CopyText{Text: card.Number}}},
		{{Text: tr(lang, "pay_other"), CallbackData: "pay:menu"}},
	}})
}

var receiptMimes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true, "application/pdf": true}

// onReceipt takes a photo or file as the proof of a payment. It reports
// false when the learner cannot be paying for anything.
func (b *Bot) onReceipt(ctx context.Context, m *telegram.Message, user *domain.User, lang string) (bool, error) {
	if b.cards == nil {
		return false, nil
	}
	latest, err := b.cards.Latest(ctx, user.ID)
	if err != nil {
		return true, err
	}
	if latest == nil || latest.Status == domain.CardApproved {
		if b.card(ctx) == nil {
			return false, nil
		}
		return true, b.offerPremium(ctx, m.Chat.ID, lang)
	}
	if latest.Status == domain.CardReview {
		return true, b.tg.SendMessage(ctx, m.Chat.ID, tr(lang, "pay_in_review"), nil)
	}

	var r domain.Receipt
	if n := len(m.Photo); n > 0 {
		r = domain.Receipt{FileID: m.Photo[n-1].FileID, UniqueID: m.Photo[n-1].FileUniqueID, Mime: "image/jpeg"}
	} else if d := m.Document; receiptMimes[d.MimeType] && d.FileSize <= maxReceiptBytes {
		r = domain.Receipt{FileID: d.FileID, UniqueID: d.FileUniqueID, Mime: d.MimeType}
	} else {
		return true, b.tg.SendMessage(ctx, m.Chat.ID, tr(lang, "pay_bad_file"), nil)
	}
	p, err := b.cards.AttachReceipt(ctx, user.ID, r)
	if err != nil {
		return true, err
	}
	b.tellAdmins(ctx, m, p)
	return true, b.tg.SendMessage(ctx, m.Chat.ID, tr(lang, "pay_receipt_ok"), nil)
}

// remindReceipt answers "I have paid" and the like while a receipt is due.
func (b *Bot) remindReceipt(ctx context.Context, chatID, userID int64, lang string) (bool, error) {
	if b.cards == nil {
		return false, nil
	}
	p, err := b.cards.Latest(ctx, userID)
	if err != nil || p == nil {
		return false, err
	}
	switch {
	case p.Status == domain.CardReview:
		return true, b.tg.SendMessage(ctx, chatID, tr(lang, "pay_in_review"), nil)
	case p.Status == domain.CardWaiting && time.Since(p.CreatedAt) < receiptReminderFor && b.card(ctx) != nil:
		return true, b.tg.SendMessage(ctx, chatID, tr(lang, "pay_send_receipt"), &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{
			{{Text: tr(lang, "pay_show_card"), CallbackData: "pay:card"}},
		}})
	}
	return false, nil
}

// tellAdmins sends the receipt to every admin. A failure is only logged: the
// receipt is in the panel either way.
func (b *Bot) tellAdmins(ctx context.Context, m *telegram.Message, p *domain.CardPayment) {
	chats, err := b.cards.AdminChats(ctx)
	if err != nil {
		b.log.Error("bot: loading admins failed", err)
		return
	}
	var markup any
	if strings.HasPrefix(b.adminURL, "https://") {
		markup = &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{
			{{Text: "✅ Adminkada tekshirish", URL: strings.TrimRight(b.adminURL, "/") + "/payments"}},
		}}
	}
	for _, chat := range chats {
		if err := b.tg.CopyMessage(ctx, chat, m.Chat.ID, m.MessageID, AdminReceiptText(p), markup); err != nil {
			b.log.Error("bot: telling an admin failed", err, map[string]any{"payment": p.ID})
		}
	}
}

// AdminReceiptText is the caption an admin sees under a new receipt.
func AdminReceiptText(p *domain.CardPayment) string {
	who := html.EscapeString(p.User.DisplayName)
	if p.Username != "" {
		who += " (@" + html.EscapeString(p.Username) + ")"
	}
	text := fmt.Sprintf("💳 <b>Yangi chek</b>\n%s\n%d kun — <b>%s so'm</b>", who, p.DurationDays, money(p.AmountUZS))
	if p.ReceiptReused {
		text += "\n\n⚠️ Aynan shu fayl boshqa to'lovda ham yuborilgan."
	}
	return text
}

// Notifier tells a learner what the admin decided.
type Notifier struct {
	tg        *telegram.Client
	webAppURL string
}

func NewNotifier(tg *telegram.Client, webAppURL string) *Notifier {
	return &Notifier{tg: tg, webAppURL: strings.TrimRight(webAppURL, "/")}
}

func (n *Notifier) CardPaymentDecided(ctx context.Context, p *domain.CardPayment) error {
	if p.ChatID == 0 {
		return errors.New("the learner has no chat with the bot")
	}
	var markup any
	if p.Status == domain.CardApproved && strings.HasPrefix(n.webAppURL, "https://") {
		markup = &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{
			{{Text: tr(langOf(p.Locale, p.TelegramLang), "btn_open_app"), WebApp: &telegram.WebAppInfo{URL: n.webAppURL}}},
		}}
	}
	return n.tg.SendMessage(ctx, p.ChatID, DecisionText(p), markup)
}

func DecisionText(p *domain.CardPayment) string {
	lang := langOf(p.Locale, p.TelegramLang)
	if p.Status == domain.CardApproved {
		until := time.Now()
		if p.PremiumUntil != nil {
			until = *p.PremiumUntil
		}
		return tr(lang, "pay_approved", until.In(domain.LearnerZone).Format("02.01.2006"))
	}
	text := tr(lang, "pay_rejected")
	if p.RejectReason != "" {
		text += "\n" + tr(lang, "pay_reason", html.EscapeString(p.RejectReason))
	}
	return text + "\n\n" + tr(lang, "pay_resend")
}

// money writes 119000 as "119 000".
func money(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + " " + s[i:]
	}
	return s
}

// groupDigits writes a card number in fours.
func groupDigits(s string) string {
	var out []string
	for ; len(s) > 4; s = s[4:] {
		out = append(out, s[:4])
	}
	return strings.Join(append(out, s), " ")
}
