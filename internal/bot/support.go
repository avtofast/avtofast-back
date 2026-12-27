package bot

import (
	"context"
	"fmt"
	"html"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/telegram"
)

// Writing to the team. The learner opens it from the app's help page or the
// menu and writes; every admin gets the question from the bot, and an admin's
// reply to that message goes back to the learner. Nobody's address is shown.

const (
	// How long after opening it, or after a question, what a learner writes
	// is still for the team, and how long after an answer.
	supportOpenFor     = time.Hour
	supportAfterAnswer = 24 * time.Hour
	// Telegram takes 4096 UTF-16 units; the rest is for our own words.
	maxSupportText = 3500
)

type adminLister interface {
	AdminChats(ctx context.Context) ([]int64, error)
}

// AnswerQuestions turns writing to the team on.
func (b *Bot) AnswerQuestions(support domain.SupportRepository, admins adminLister) {
	b.support, b.admins = support, admins
}

// helpStart: /start help, the link on the app's help page.
func helpStart(text string) bool {
	parts := strings.Fields(text)
	return len(parts) == 2 && strings.EqualFold(parts[1], "help")
}

func (b *Bot) openSupport(ctx context.Context, chatID, userID int64, lang string) error {
	if err := b.support.Open(ctx, userID, time.Now().Add(supportOpenFor)); err != nil {
		return err
	}
	return b.tg.SendMessage(ctx, chatID, tr(lang, "support_ask"), &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{
		{{Text: tr(lang, "support_cancel"), CallbackData: "help:close"}},
	}})
}

// closeSupport: the learner has gone on to something else.
func (b *Bot) closeSupport(ctx context.Context, userID int64) {
	if b.support == nil {
		return
	}
	if err := b.support.Close(ctx, userID); err != nil {
		b.log.Error("bot: closing support failed", err)
	}
}

// onSupport takes a message that is an admin's answer or a learner's
// question. It reports false for any other.
func (b *Bot) onSupport(ctx context.Context, m *telegram.Message, user *domain.User, lang string) (bool, error) {
	if b.support == nil {
		return false, nil
	}
	if m.ReplyToMessage != nil {
		q, err := b.support.ByCopy(ctx, m.Chat.ID, m.ReplyToMessage.MessageID)
		if err != nil {
			return true, err
		}
		if q != nil {
			// Somebody who is no longer an admin still has the old messages.
			admins, err := b.admins.AdminChats(ctx)
			if err != nil {
				return true, err
			}
			if slices.Contains(admins, m.Chat.ID) {
				return true, b.answerQuestion(ctx, m, user.ID, q)
			}
		}
	}
	open, err := b.support.IsOpen(ctx, user.ID)
	if err != nil || !open {
		return false, err
	}
	// A picture from somebody who has a transfer to prove is the receipt.
	if len(m.Photo) > 0 || m.Document != nil {
		if due, err := b.receiptDue(ctx, user.ID); err != nil || due {
			return false, err
		}
	}
	return true, b.takeQuestion(ctx, m, user, lang)
}

func (b *Bot) receiptDue(ctx context.Context, userID int64) (bool, error) {
	if b.cards == nil {
		return false, nil
	}
	p, err := b.cards.Latest(ctx, userID)
	if err != nil || p == nil {
		return false, err
	}
	return p.Status == domain.CardWaiting && time.Since(p.CreatedAt) < receiptReminderFor, nil
}

func (b *Bot) takeQuestion(ctx context.Context, m *telegram.Message, user *domain.User, lang string) error {
	q := &domain.SupportQuestion{UserID: user.ID, ChatID: m.Chat.ID, MessageID: m.MessageID}
	more, err := b.support.Ask(ctx, q)
	if err != nil {
		return err
	}
	if !b.passToAdmins(ctx, m, q) {
		return b.tg.SendMessage(ctx, m.Chat.ID, tr(lang, "support_failed"), nil)
	}
	if err := b.support.Open(ctx, user.ID, time.Now().Add(supportOpenFor)); err != nil {
		return err
	}
	// Several messages or pictures in a row get one "received".
	if more {
		return nil
	}
	return b.tg.SendMessage(ctx, m.Chat.ID, tr(lang, "support_received"), nil)
}

// passToAdmins says whether at least one admin got the question.
func (b *Bot) passToAdmins(ctx context.Context, m *telegram.Message, q *domain.SupportQuestion) bool {
	chats, err := b.admins.AdminChats(ctx)
	if err != nil {
		b.log.Error("bot: loading admins failed", err)
		return false
	}
	passed := false
	for _, chat := range chats {
		if err := b.passToAdmin(ctx, chat, m, q); err != nil {
			b.log.Error("bot: passing a question on failed", err, map[string]any{"question": q.ID})
			continue
		}
		passed = true
	}
	if !passed {
		b.log.Error("bot: a question reached no admin", nil, map[string]any{"question": q.ID, "admins": len(chats)})
	}
	return passed
}

func (b *Bot) passToAdmin(ctx context.Context, chat int64, m *telegram.Message, q *domain.SupportQuestion) error {
	inline := m.Text != "" && textLength(m.Text) <= maxSupportText
	note, err := b.tg.Send(ctx, chat, AdminQuestionText(m.From, m.Text, inline), nil, 0)
	if err != nil {
		return err
	}
	if err := b.support.AddCopy(ctx, q.ID, chat, note); err != nil {
		return err
	}
	if inline {
		return nil
	}
	// A picture, a voice message or a very long text follows as it is.
	id, err := b.tg.Copy(ctx, chat, m.Chat.ID, m.MessageID, note)
	if err != nil {
		return err
	}
	return b.support.AddCopy(ctx, q.ID, chat, id)
}

// AdminQuestionText is what an admin sees: who asks, and the question.
func AdminQuestionText(from *telegram.User, question string, inline bool) string {
	name := strings.TrimSpace(from.FirstName + " " + from.LastName)
	if name == "" {
		name = "Foydalanuvchi"
	}
	text := fmt.Sprintf(`✉️ <b>Savol</b>: <a href="tg://user?id=%d">%s</a>`, from.ID, html.EscapeString(name))
	if from.Username != "" {
		text += " (@" + html.EscapeString(from.Username) + ")"
	}
	if inline {
		text += "\n\n" + html.EscapeString(question)
	}
	return text + "\n\n<i>Javob berish uchun shu xabarga reply qiling.</i>"
}

func (b *Bot) answerQuestion(ctx context.Context, m *telegram.Message, adminID int64, q *domain.SupportQuestion) error {
	var err error
	if m.Text != "" && textLength(m.Text) <= maxSupportText {
		lang := langOf(q.Locale, q.TelegramLang)
		_, err = b.tg.Send(ctx, q.ChatID, tr(lang, "support_answer")+"\n\n"+html.EscapeString(m.Text), nil, q.MessageID)
	} else {
		_, err = b.tg.Copy(ctx, q.ChatID, m.Chat.ID, m.MessageID, q.MessageID)
	}
	if telegram.IsForbidden(err) {
		_ = b.repo.MarkBlocked(ctx, q.ChatID)
		return b.tg.SendMessage(ctx, m.Chat.ID, "❌ Yetib bormadi: foydalanuvchi botni bloklagan.", nil)
	}
	if err != nil {
		_ = b.tg.SendMessage(ctx, m.Chat.ID, "❌ Javob yuborilmadi. Birozdan keyin qayta urinib ko'ring.", nil)
		return err
	}
	// What the learner writes next is most likely about the answer.
	if err := b.support.Open(ctx, q.UserID, time.Now().Add(supportAfterAnswer)); err != nil {
		b.log.Error("bot: keeping support open failed", err)
	}
	if err := b.support.Answered(ctx, q.ID, adminID); err != nil {
		b.log.Error("bot: marking a question answered failed", err)
	}
	return b.tg.SendMessage(ctx, m.Chat.ID, "✅ Javobingiz yuborildi.", nil)
}

// textLength counts the way Telegram's limit does.
func textLength(s string) int {
	return len(utf16.Encode([]rune(s)))
}
