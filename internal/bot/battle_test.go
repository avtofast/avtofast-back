package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/avtofast/avtofast-back/pkg/telegram"
)

type fakeBattles struct {
	domain.BattleRepository
	battle *domain.Battle
}

func (f fakeBattles) Get(_ context.Context, id string) (*domain.Battle, error) {
	if f.battle == nil || f.battle.PublicID != id {
		return nil, nil
	}
	return f.battle, nil
}

func TestBattleCallByLink(t *testing.T) {
	const code = "duel_01ABC"
	aziz := &domain.BattlePlayer{UserID: 1, Name: "Aziz <i>"}
	me := &domain.BattlePlayer{UserID: learner * 10, Name: "Ali"}
	open := func(players ...*domain.BattlePlayer) *domain.Battle {
		return &domain.Battle{PublicID: code, Kind: domain.BattleFriend, Status: domain.BattleWaiting, CreatedAt: time.Now(), Players: players}
	}
	old := open(aziz)
	old.CreatedAt = time.Now().Add(-25 * time.Hour)
	over := open(aziz, me)
	over.Status = domain.BattleFinished
	call := tr(langUz, "battle_call", "Aziz &lt;i&gt;")
	for name, c := range map[string]struct {
		battle *domain.Battle
		want   string
	}{
		"called":              {open(aziz), call},
		"called, opens again": {open(aziz, me), call},
		"own link":            {open(me), tr(langUz, "battle_own")},
		"the friend is there": {open(me, aziz), tr(langUz, "battle_joined", "Aziz &lt;i&gt;")},
		"somebody else came":  {open(aziz, &domain.BattlePlayer{UserID: 5}), tr(langUz, "battle_closed")},
		"too old":             {old, tr(langUz, "battle_closed")},
		"over":                {over, tr(langUz, "battle_closed")},
		"none":                {nil, tr(langUz, "battle_closed")},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.bot.CallToBattles(fakeBattles{battle: c.battle})
			got := w.say(learner, telegram.Message{MessageID: 1, Text: "/start " + code})
			if len(got) != 1 || got[0].text != c.want {
				t.Fatalf("got %+v, want %q", got, c.want)
			}
		})
	}
	if StartSource("/start "+code) != "" {
		t.Fatal("a call is counted as a source")
	}
}

func TestRivalIsWrittenTo(t *testing.T) {
	w := newWorld(t)
	n := NewNotifier(telegram.NewClient("T"), "https://app.example/")
	for _, rematch := range []bool{false, true} {
		if err := n.CallToBattle(context.Background(), usecase.BattleCall{ChatID: learner, Locale: "ru", BattleID: "duel_1", Rival: "", Rematch: rematch}); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.sent) != 2 || !strings.Contains(w.sent[0].text, "Ваш друг") || w.sent[0].text == w.sent[1].text {
		t.Fatalf("sent %+v", w.sent)
	}
}
