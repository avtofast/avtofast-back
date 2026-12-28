// Package bot is the Avtofast Telegram bot: the front door (/start,
// registration, the placement test), daily study reminders, and the way back
// into the Mini App.
package bot

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/logger"
	"github.com/avtofast/avtofast-back/pkg/telegram"
)

// ReminderTimes are the reminder slots offered in the bot (Tashkent time).
var ReminderTimes = []string{"08:00", "12:00", "18:00", "19:00", "21:00"}

type Bot struct {
	tg        *telegram.Client
	users     domain.UserRepository
	repo      domain.BotRepository
	learning  domain.LearningRepository
	webLogin  domain.WebLoginRepository // nil: browser sign-in is off
	webAppURL string
	log       *logger.Logger

	// Selling Premium by card transfer; nil: off.
	cards    domain.CardPaymentRepository
	plans    planLister
	adminURL string

	// Questions to the team; nil: off.
	support domain.SupportRepository
	admins  adminLister

	// Calls to a battle ("Bellashuv"); nil: off.
	battles domain.BattleRepository
}

func New(tg *telegram.Client, users domain.UserRepository, repo domain.BotRepository, learning domain.LearningRepository,
	webLogin domain.WebLoginRepository, webAppURL string, log *logger.Logger) *Bot {
	return &Bot{tg: tg, users: users, repo: repo, learning: learning, webLogin: webLogin, webAppURL: strings.TrimRight(webAppURL, "/"), log: log}
}

// canOpenApp: Telegram opens Mini Apps only over HTTPS.
func (b *Bot) canOpenApp() bool {
	return strings.HasPrefix(b.webAppURL, "https://")
}

// appURL is the Mini App with an entry point: "diagnostic", "lesson" or "".
func (b *Bot) appURL(entry string) string {
	if entry == "" {
		return b.webAppURL
	}
	return b.webAppURL + "/?entry=" + url.QueryEscape(entry)
}

// Setup runs once at start: commands and the menu button.
func (b *Bot) Setup(ctx context.Context) error {
	if err := b.tg.DeleteWebhook(ctx); err != nil {
		return err
	}
	// The default list is Uzbek; Telegram shows the Russian one to people
	// whose Telegram is in Russian.
	for _, l := range []struct{ lang, code string }{{langUz, ""}, {langRu, "ru"}} {
		if err := b.tg.SetMyCommands(ctx, []telegram.BotCommand{
			{Command: "start", Description: tr(l.lang, "cmd_start")},
			{Command: "dars", Description: tr(l.lang, "cmd_lesson")},
			{Command: "premium", Description: tr(l.lang, "cmd_premium")},
			{Command: "eslatma", Description: tr(l.lang, "cmd_reminder")},
			{Command: "yordam", Description: tr(l.lang, "cmd_help")},
		}, l.code); err != nil {
			return err
		}
	}
	if b.canOpenApp() {
		return b.tg.SetMenuButton(ctx, "Avtofast", b.appURL(""))
	}
	b.log.Info("WEBAPP_URL is not an https:// address; Mini App buttons are hidden")
	return nil
}

// Poll receives updates until ctx ends.
func (b *Bot) Poll(ctx context.Context) {
	var offset int64
	for ctx.Err() == nil {
		updates, err := b.tg.GetUpdates(ctx, offset, 50)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			wait := 3 * time.Second
			if apiErr, ok := err.(*telegram.APIError); ok && apiErr.RetryAfter > 0 {
				wait = time.Duration(apiErr.RetryAfter) * time.Second
			}
			b.log.Error("bot: getUpdates failed", err)
			sleep(ctx, wait)
			continue
		}
		for _, u := range updates {
			offset = u.UpdateID + 1
			b.safeHandle(ctx, u)
		}
	}
}

func (b *Bot) safeHandle(ctx context.Context, u telegram.Update) {
	defer func() {
		if r := recover(); r != nil {
			b.log.Error("bot: handler panicked", fmt.Errorf("%v", r))
		}
	}()
	hctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var err error
	switch {
	case u.Message != nil:
		err = b.onMessage(hctx, u.Message)
	case u.CallbackQuery != nil:
		err = b.onCallback(hctx, u.CallbackQuery)
	}
	if err != nil {
		b.log.Error("bot: update failed", err)
	}
}

// register makes sure the Telegram user has an Avtofast account — the same
// one the Mini App signs into — and that the bot may write to them.
func (b *Bot) register(ctx context.Context, from *telegram.User, chatID int64, source string) (*domain.User, error) {
	name := strings.TrimSpace(from.FirstName + " " + from.LastName)
	if name == "" {
		name = from.Username
	}
	if name == "" {
		name = fmt.Sprintf("Telegram User %d", from.ID)
	}
	user, err := b.users.GetOrCreateByProvider(ctx, "telegram", fmt.Sprintf("tg_%d", from.ID), "", "", name)
	if err != nil {
		return nil, err
	}
	err = b.repo.UpsertBotUser(ctx, &domain.BotUser{
		TelegramID: from.ID, UserID: user.ID, ChatID: chatID, Username: from.Username,
		LanguageCode: from.LanguageCode, StartSource: source,
	})
	return user, err
}

// langFor is the language to write to this learner in.
func (b *Bot) langFor(ctx context.Context, userID int64, telegramLang string) string {
	prefs, _ := b.repo.PreferredLocale(ctx, userID)
	return langOf(prefs, telegramLang)
}

var sourcePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// StartSource is the /start payload if it is a plain tag, else "". A
// browser sign-in payload is not a source, and neither is a call to a battle.
func StartSource(text string) string {
	parts := strings.Fields(text)
	if len(parts) < 2 || !sourcePattern.MatchString(parts[1]) || strings.HasPrefix(parts[1], domain.WebLoginPrefix) || strings.HasPrefix(parts[1], domain.BattlePrefix) {
		return ""
	}
	return strings.ToLower(parts[1])
}

// webLoginCode is the secret of a browser sign-in /start payload, or "".
func webLoginCode(text string) string {
	parts := strings.Fields(text)
	if len(parts) < 2 || !strings.HasPrefix(parts[1], domain.WebLoginPrefix) {
		return ""
	}
	return strings.TrimPrefix(parts[1], domain.WebLoginPrefix)
}

func (b *Bot) onMessage(ctx context.Context, m *telegram.Message) error {
	if m.From == nil || m.Chat.Type != "private" {
		return nil
	}
	text := strings.TrimSpace(m.Text)
	command := ""
	if fields := strings.Fields(text); len(fields) > 0 && strings.HasPrefix(fields[0], "/") {
		// "/start@avtofast_bot payload" → "/start"
		command = strings.ToLower(strings.SplitN(fields[0], "@", 2)[0])
	}

	switch {
	case m.Contact != nil:
		return b.onContact(ctx, m)
	case command == "/start":
		user, err := b.register(ctx, m.From, m.Chat.ID, StartSource(text))
		if err != nil {
			return err
		}
		lang := b.langFor(ctx, user.ID, m.From.LanguageCode)
		if code := webLoginCode(text); code != "" {
			return b.askWebLogin(ctx, m.Chat.ID, code, lang)
		}
		if code := battleCode(text); code != "" && b.battles != nil {
			b.closeSupport(ctx, user.ID)
			return b.showBattleCall(ctx, m.Chat.ID, user.ID, code, lang)
		}
		// From an ad or the app's Premium button: straight to buying.
		if rest, ok := premiumStart(text); ok && b.card(ctx) != nil {
			b.closeSupport(ctx, user.ID)
			return b.startPremium(ctx, m.Chat.ID, user.ID, lang, rest)
		}
		if helpStart(text) && b.support != nil {
			return b.openSupport(ctx, m.Chat.ID, user.ID, lang)
		}
		if err := b.tg.SendMessage(ctx, m.Chat.ID, WelcomeText(lang, m.From.FirstName), nil); err != nil {
			return b.handleSendErr(ctx, m.Chat.ID, err)
		}
		if user.Phone == "" {
			return b.askPhone(ctx, m.Chat.ID, lang)
		}
		return b.sendMenu(ctx, m.Chat.ID, user.ID, lang)
	}

	user, err := b.register(ctx, m.From, m.Chat.ID, "")
	if err != nil {
		return err
	}
	lang := b.langFor(ctx, user.ID, m.From.LanguageCode)
	if command == "" && text != tr(langUz, "later") && text != tr(langRu, "later") {
		if handled, err := b.onSupport(ctx, m, user, lang); handled || err != nil {
			return err
		}
	}
	if len(m.Photo) > 0 || m.Document != nil {
		if handled, err := b.onReceipt(ctx, m, user, lang); handled || err != nil {
			return err
		}
	}
	switch command {
	case "/premium":
		b.closeSupport(ctx, user.ID)
		return b.offerPremium(ctx, m.Chat.ID, lang)
	case "/eslatma":
		return b.tg.SendMessage(ctx, m.Chat.ID, tr(lang, "ask_reminder"), reminderKeyboard(lang))
	case "/yordam":
		return b.tg.SendMessage(ctx, m.Chat.ID, tr(lang, "help"), b.menuKeyboard(ctx, user.ID, lang))
	}
	if text == tr(langUz, "later") || text == tr(langRu, "later") {
		if err := b.tg.SendMessage(ctx, m.Chat.ID, tr(lang, "phone_later"), telegram.RemoveKeyboard{RemoveKeyboard: true}); err != nil {
			return err
		}
	}
	if command == "" {
		if handled, err := b.remindReceipt(ctx, m.Chat.ID, user.ID, lang); handled || err != nil {
			return err
		}
	}
	return b.sendMenu(ctx, m.Chat.ID, user.ID, lang)
}

func (b *Bot) askPhone(ctx context.Context, chatID int64, lang string) error {
	return b.tg.SendMessage(ctx, chatID, tr(lang, "ask_phone"),
		telegram.ReplyKeyboard{
			Keyboard:        [][]telegram.KeyboardButton{{{Text: tr(lang, "share_phone"), RequestContact: true}}, {{Text: tr(lang, "later")}}},
			ResizeKeyboard:  true,
			OneTimeKeyboard: true,
		})
}

func (b *Bot) onContact(ctx context.Context, m *telegram.Message) error {
	// Only the learner's own number, shared with the button — not a contact
	// card of somebody else.
	user, err := b.register(ctx, m.From, m.Chat.ID, "")
	if err != nil {
		return err
	}
	lang := b.langFor(ctx, user.ID, m.From.LanguageCode)
	if m.Contact.UserID != m.From.ID {
		return b.tg.SendMessage(ctx, m.Chat.ID, tr(lang, "own_phone_only"), nil)
	}
	phone := m.Contact.PhoneNumber
	if !strings.HasPrefix(phone, "+") {
		phone = "+" + phone
	}
	if err := b.repo.SetPhone(ctx, user.ID, phone); err != nil {
		return err
	}
	if err := b.tg.SendMessage(ctx, m.Chat.ID, tr(lang, "phone_saved"), telegram.RemoveKeyboard{RemoveKeyboard: true}); err != nil {
		return err
	}
	return b.sendMenu(ctx, m.Chat.ID, user.ID, lang)
}

func (b *Bot) hasDiagnostic(ctx context.Context, userID int64) bool {
	if b.learning == nil {
		return false
	}
	d, err := b.learning.LatestDiagnostic(ctx, userID)
	return err == nil && d != nil
}

func (b *Bot) sendMenu(ctx context.Context, chatID, userID int64, lang string) error {
	text := tr(lang, "menu_diagnostic")
	if b.hasDiagnostic(ctx, userID) {
		text = tr(lang, "menu_lesson")
	}
	if !b.canOpenApp() {
		text += tr(lang, "no_app_url")
	}
	return b.tg.SendMessage(ctx, chatID, text, b.menuKeyboard(ctx, userID, lang))
}

func (b *Bot) menuKeyboard(ctx context.Context, userID int64, lang string) *telegram.InlineKeyboard {
	var rows [][]telegram.InlineButton
	if b.canOpenApp() {
		if b.hasDiagnostic(ctx, userID) {
			rows = append(rows, []telegram.InlineButton{{Text: tr(lang, "btn_lesson"), WebApp: &telegram.WebAppInfo{URL: b.appURL("lesson")}}})
		} else {
			rows = append(rows, []telegram.InlineButton{{Text: tr(lang, "btn_diagnostic"), WebApp: &telegram.WebAppInfo{URL: b.appURL("diagnostic")}}})
		}
		rows = append(rows, []telegram.InlineButton{{Text: tr(lang, "btn_open_app"), WebApp: &telegram.WebAppInfo{URL: b.appURL("")}}})
	}
	if b.card(ctx) != nil {
		rows = append(rows, []telegram.InlineButton{{Text: tr(lang, "btn_premium"), CallbackData: "pay:menu"}})
	}
	rows = append(rows, []telegram.InlineButton{{Text: tr(lang, "btn_reminder"), CallbackData: "remind:menu"}})
	if b.support != nil {
		rows = append(rows, []telegram.InlineButton{{Text: tr(lang, "btn_support"), CallbackData: "help:ask"}})
	}
	return &telegram.InlineKeyboard{InlineKeyboard: rows}
}

func reminderKeyboard(lang string) *telegram.InlineKeyboard {
	var row []telegram.InlineButton
	for _, t := range ReminderTimes {
		row = append(row, telegram.InlineButton{Text: t, CallbackData: "remind:" + t})
	}
	return &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{
		row[:3], row[3:],
		{{Text: tr(lang, "btn_reminder_off"), CallbackData: "remind:off"}},
	}}
}

func (b *Bot) onCallback(ctx context.Context, q *telegram.CallbackQuery) error {
	if q.Message == nil {
		return b.tg.AnswerCallbackQuery(ctx, q.ID, "")
	}
	chatID := q.Message.Chat.ID
	user, err := b.register(ctx, &q.From, chatID, "")
	if err != nil {
		return err
	}
	lang := b.langFor(ctx, user.ID, q.From.LanguageCode)
	switch data := q.Data; {
	case strings.HasPrefix(data, "weblogin:"):
		return b.onWebLoginDecision(ctx, q, user.ID, lang)
	case data == "help:ask" && b.support != nil:
		_ = b.tg.AnswerCallbackQuery(ctx, q.ID, "")
		return b.openSupport(ctx, chatID, user.ID, lang)
	case data == "help:close":
		_ = b.tg.AnswerCallbackQuery(ctx, q.ID, "")
		b.closeSupport(ctx, user.ID)
		return b.sendMenu(ctx, chatID, user.ID, lang)
	case strings.HasPrefix(data, "pay:"):
		_ = b.tg.AnswerCallbackQuery(ctx, q.ID, "")
		b.closeSupport(ctx, user.ID)
		return b.onPay(ctx, chatID, user.ID, strings.TrimPrefix(data, "pay:"), lang)
	case data == "remind:menu":
		_ = b.tg.AnswerCallbackQuery(ctx, q.ID, "")
		return b.tg.SendMessage(ctx, chatID, tr(lang, "ask_reminder"), reminderKeyboard(lang))
	case data == "remind:off":
		if err := b.repo.SetReminder(ctx, user.ID, false, ""); err != nil {
			return err
		}
		_ = b.tg.AnswerCallbackQuery(ctx, q.ID, tr(lang, "reminders_off_ok"))
		return b.tg.SendMessage(ctx, chatID, tr(lang, "reminders_off"), nil)
	case strings.HasPrefix(data, "remind:") && isReminderTime(strings.TrimPrefix(data, "remind:")):
		at := strings.TrimPrefix(data, "remind:")
		if err := b.repo.SetReminder(ctx, user.ID, true, at); err != nil {
			return err
		}
		_ = b.tg.AnswerCallbackQuery(ctx, q.ID, tr(lang, "saved"))
		return b.tg.SendMessage(ctx, chatID, tr(lang, "reminder_set", at), nil)
	}
	return b.tg.AnswerCallbackQuery(ctx, q.ID, "")
}

func isReminderTime(s string) bool {
	return slices.Contains(ReminderTimes, s)
}

func (b *Bot) handleSendErr(ctx context.Context, chatID int64, err error) error {
	if telegram.IsForbidden(err) {
		_ = b.repo.MarkBlocked(ctx, chatID)
		return nil
	}
	return err
}

// RunReminders sends the daily study reminders, checking once a minute.
func (b *Bot) RunReminders(ctx context.Context) {
	for {
		now := time.Now().In(domain.LearnerZone)
		next := now.Truncate(time.Minute).Add(time.Minute)
		sleep(ctx, next.Sub(now)+time.Second)
		if ctx.Err() != nil {
			return
		}
		b.sendDueReminders(ctx, time.Now().In(domain.LearnerZone))
	}
}

func (b *Bot) sendDueReminders(ctx context.Context, now time.Time) {
	hhmm, today := now.Format("15:04"), now.Format("2006-01-02")
	targets, err := b.repo.DueReminders(ctx, hhmm, today)
	if err != nil {
		b.log.Error("bot: loading reminders failed", err)
		return
	}
	for _, t := range targets {
		var markup any
		if b.canOpenApp() {
			entry := "lesson"
			if !t.HasDiagnostic {
				entry = "diagnostic"
			}
			markup = &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{
				{{Text: ReminderButton(t), WebApp: &telegram.WebAppInfo{URL: b.appURL(entry)}}},
			}}
		}
		err := b.tg.SendMessage(ctx, t.ChatID, ReminderText(t), markup)
		if telegram.IsForbidden(err) {
			_ = b.repo.MarkBlocked(ctx, t.ChatID)
		} else if err != nil {
			b.log.Error("bot: reminder failed", err, map[string]any{"userId": t.UserID})
			continue
		}
		_ = b.repo.MarkReminded(ctx, t.UserID, today)
		// Telegram allows ~30 messages a second across chats.
		sleep(ctx, 50*time.Millisecond)
	}
	if len(targets) > 0 {
		b.log.Info("bot: reminders sent", map[string]any{"at": hhmm, "count": len(targets)})
	}
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// --- Texts ---

func WelcomeText(lang, firstName string) string {
	name := html.EscapeString(strings.TrimSpace(firstName))
	greeting := tr(lang, "hello")
	if name != "" {
		greeting = tr(lang, "hello_name", name)
	}
	return greeting + tr(lang, "welcome")
}

// ReminderText is the day's nudge, built from what is actually waiting.
func ReminderText(t domain.ReminderTarget) string {
	lang := langOf(t.Locale, t.TelegramLang)
	name := html.EscapeString(strings.TrimSpace(t.FirstName))
	if name == "" || strings.HasPrefix(name, "Telegram") || strings.HasPrefix(name, "Mehmon") {
		name = ""
	}
	var lead string
	switch {
	case !t.HasDiagnostic:
		lead = tr(lang, "rem_diagnostic")
	case t.DueMistakes > 0:
		lead = tr(lang, "rem_due", t.DueMistakes)
	default:
		goal := max(t.DailyGoal, 10)
		lead = tr(lang, "rem_lesson", goal, domain.StudyMinutes(goal))
	}
	if name != "" {
		lead = name + ", " + lowerFirst(lead)
	}
	if t.StreakDays > 1 {
		lead += tr(lang, "rem_streak", t.StreakDays)
	}
	return lead
}

func ReminderButton(t domain.ReminderTarget) string {
	lang := langOf(t.Locale, t.TelegramLang)
	switch {
	case !t.HasDiagnostic:
		return tr(lang, "rem_btn_diag")
	case t.DueMistakes > 0:
		return tr(lang, "rem_btn_due")
	default:
		return tr(lang, "rem_btn_lesson")
	}
}

func lowerFirst(s string) string {
	if s == "" || strings.HasPrefix(s, "<") {
		return s
	}
	r := []rune(s)
	return strings.ToLower(string(r[0])) + string(r[1:])
}

// --- Browser sign-in ---

// askWebLogin asks the learner to confirm a sign-in a browser started. It
// names the browser, because the link could have been sent by someone else:
// confirming would hand them this account.
func (b *Bot) askWebLogin(ctx context.Context, chatID int64, code, lang string) error {
	if b.webLogin == nil {
		return nil
	}
	link, err := b.webLogin.LinkByHash(ctx, domain.WebLoginHash(code))
	if err != nil {
		return err
	}
	if link == nil || link.Status != domain.WebLoginPending || time.Now().After(link.ExpiresAt) {
		return b.tg.SendMessage(ctx, chatID, tr(lang, "login_expired"), nil)
	}
	device := DescribeUserAgent(link.UserAgent)
	if device == "Brauzer" {
		device = tr(lang, "browser")
	}
	text := tr(lang, "login_ask", html.EscapeString(device))
	return b.tg.SendMessage(ctx, chatID, text, &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{{
		{Text: tr(lang, "login_yes"), CallbackData: fmt.Sprintf("weblogin:ok:%d", link.ID)},
		{Text: tr(lang, "login_no"), CallbackData: fmt.Sprintf("weblogin:no:%d", link.ID)},
	}}})
}

func (b *Bot) onWebLoginDecision(ctx context.Context, q *telegram.CallbackQuery, userID int64, lang string) error {
	parts := strings.Split(q.Data, ":")
	if b.webLogin == nil || len(parts) != 3 {
		return b.tg.AnswerCallbackQuery(ctx, q.ID, "")
	}
	var linkID int64
	if _, err := fmt.Sscan(parts[2], &linkID); err != nil {
		return b.tg.AnswerCallbackQuery(ctx, q.ID, "")
	}
	approve := parts[1] == "ok"
	changed, err := b.webLogin.Decide(ctx, linkID, approve, userID)
	if err != nil {
		return err
	}
	chatID := q.Message.Chat.ID
	switch {
	case !changed:
		_ = b.tg.AnswerCallbackQuery(ctx, q.ID, tr(lang, "login_stale_short"))
		return b.tg.SendMessage(ctx, chatID, tr(lang, "login_stale"), nil)
	case approve:
		_ = b.tg.AnswerCallbackQuery(ctx, q.ID, tr(lang, "login_ok_short"))
		return b.tg.SendMessage(ctx, chatID, tr(lang, "login_ok"), nil)
	default:
		_ = b.tg.AnswerCallbackQuery(ctx, q.ID, tr(lang, "login_no_short"))
		return b.tg.SendMessage(ctx, chatID, tr(lang, "login_rejected"), nil)
	}
}

// DescribeUserAgent turns a User-Agent into "Chrome, Windows".
func DescribeUserAgent(ua string) string {
	browser := "Brauzer"
	for _, b := range []struct{ token, name string }{
		{"YaBrowser", "Yandex Browser"}, {"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"},
		{"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	} {
		if strings.Contains(ua, b.token) {
			browser = b.name
			break
		}
	}
	system := ""
	for _, o := range []struct{ token, name string }{
		{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Windows", "Windows"},
		{"Mac OS X", "macOS"}, {"Linux", "Linux"},
	} {
		if strings.Contains(ua, o.token) {
			system = o.name
			break
		}
	}
	if system == "" {
		return browser
	}
	return browser + ", " + system
}
