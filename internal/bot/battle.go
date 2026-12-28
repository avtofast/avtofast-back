package bot

import (
	"context"
	"html"
	"strings"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/avtofast/avtofast-back/pkg/telegram"
)

// CallToBattles lets a friend answer a call to a battle by its link.
func (b *Bot) CallToBattles(battles domain.BattleRepository) { b.battles = battles }

// battleCode is the battle in a /start payload, or "".
func battleCode(text string) string {
	parts := strings.Fields(text)
	if len(parts) < 2 || !strings.HasPrefix(parts[1], domain.BattlePrefix) || !sourcePattern.MatchString(parts[1]) {
		return ""
	}
	return parts[1]
}

func battleName(name, lang string) string {
	if name == "" {
		return tr(lang, "battle_somebody")
	}
	return html.EscapeString(name)
}

func (b *Bot) showBattleCall(ctx context.Context, chatID, userID int64, code, lang string) error {
	battle, err := b.battles.Get(ctx, code)
	if err != nil {
		return err
	}
	text, button, entry := tr(lang, "battle_closed"), "btn_battles", "battle"
	if battle != nil {
		me, rival := battle.Of(userID)
		open := battle.Status == domain.BattleWaiting && time.Since(battle.CreatedAt) < domain.BattleInviteLife
		switch {
		case open && me != nil && rival == nil:
			text, button, entry = tr(lang, "battle_own"), "btn_battle", code
		case me != nil && (open || battle.Status == domain.BattlePlaying), open && me == nil && len(battle.Players) == 1:
			// Whoever called may be the one opening the link; the friend is there.
			key, name := "battle_call", battle.Players[0].Name
			if me == battle.Players[0] {
				key, name = "battle_joined", rival.Name
			}
			text, button, entry = tr(lang, key, battleName(name, lang)), "btn_battle", code
		}
	}
	return b.handleSendErr(ctx, chatID, b.tg.SendMessage(ctx, chatID, text, battleButton(b.canOpenApp(), b.appURL(entry), tr(lang, button))))
}

func battleButton(canOpen bool, url, text string) any {
	if !canOpen {
		return nil
	}
	return &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{{{Text: text, WebApp: &telegram.WebAppInfo{URL: url}}}}}
}

// CallToBattle tells a learner that the rival is waiting.
func (n *Notifier) CallToBattle(ctx context.Context, call usecase.BattleCall) error {
	lang := langOf(call.Locale, call.TelegramLang)
	key := "battle_joined"
	if call.Rematch {
		key = "battle_rematch"
	}
	markup := battleButton(strings.HasPrefix(n.webAppURL, "https://"), n.webAppURL+"/?entry="+call.BattleID, tr(lang, "btn_battle"))
	return n.tg.SendMessage(ctx, call.ChatID, tr(lang, key, battleName(call.Rival, lang)), markup)
}
