package postgres_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/config"
	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/postgres"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const battlePack = "uz-theory-2026-09"

type calls []usecase.BattleCall

func (c *calls) CallToBattle(_ context.Context, call usecase.BattleCall) error {
	*c = append(*c, call)
	return nil
}

type battleWorld struct {
	*testing.T
	ctx    context.Context
	db     *postgres.DB
	uc     *usecase.BattleUsecase
	repo   *postgres.BattleRepository
	calls  *calls
	users  *postgres.UserRepository
	answer map[string]string
}

// Against a migrated development database, like TestFunnel.
func newBattleWorld(t *testing.T) *battleWorld {
	if os.Getenv("TEST_POSTGRES") == "" {
		t.Skip("TEST_POSTGRES is not set")
	}
	t.Chdir("../../..")
	cfg, err := config.Load("")
	require.NoError(t, err)
	require.True(t, cfg.IsDevelopment())
	ctx := context.Background()
	db, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	users, content := postgres.NewUserRepository(db), postgres.NewContentRepository(db)
	practice, mistakes, dash := postgres.NewPracticeRepository(db, content), postgres.NewMistakeRepository(db, content), postgres.NewDashboardRepository(db)
	sessions := usecase.NewPracticeUsecase(practice, content, mistakes, dash, postgres.NewEntitlementRepository(db))
	w := &battleWorld{T: t, ctx: ctx, db: db, repo: postgres.NewBattleRepository(db), calls: &calls{}, users: users, answer: map[string]string{}}
	w.uc = usecase.NewBattleUsecase(w.repo, content, practice, mistakes, dash, users, sessions, w.calls)
	clean := func() {
		_, _ = db.Pool.Exec(ctx, `DELETE FROM battles b USING battle_players p JOIN users u ON u.id = p.user_id
		                         WHERE p.battle_id = b.id AND u.provider_id LIKE 'battle_test_%'`)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM users WHERE provider_id LIKE 'battle_test_%'`)
	}
	clean()
	t.Cleanup(func() { clean(); db.Pool.Close() })
	return w
}

func (w *battleWorld) user(name, provider string) int64 {
	w.Helper()
	u, err := w.users.GetOrCreateByProvider(w.ctx, provider, "battle_test_"+name, "", "", name+" Karimov")
	require.NoError(w, err)
	return u.ID
}

func (w *battleWorld) create(user int64, kind string) *usecase.BattleView {
	w.Helper()
	v, err := w.uc.Create(w.ctx, user, usecase.CreateBattleRequest{PackID: battlePack, Kind: kind, Locale: domain.LocaleRu})
	require.NoError(w, err)
	return v
}

func (w *battleWorld) get(user int64, id string) *usecase.BattleView {
	w.Helper()
	v, err := w.uc.Get(w.ctx, user, id, domain.LocaleRu, false)
	require.NoError(w, err)
	return v
}

func (w *battleWorld) leave(user int64, id string, giveUp bool) {
	w.Helper()
	_, err := w.uc.Leave(w.ctx, user, id, domain.LocaleRu, giveUp)
	require.NoError(w, err)
}

// begin puts the start of the battle into the past, so that the countdown and
// the pauses between questions need not be waited for.
func (w *battleWorld) begin(id string) {
	w.Helper()
	_, err := w.db.Pool.Exec(w.ctx, `UPDATE battles SET started_at = NOW() - INTERVAL '20 seconds' WHERE public_id = $1`, id)
	require.NoError(w, err)
}

// play answers the questions: right for '1', wrong for '0'.
func (w *battleWorld) play(user int64, id, marks string) *usecase.BattleView {
	w.Helper()
	b, err := w.repo.Get(w.ctx, id)
	require.NoError(w, err)
	var v *usecase.BattleView
	for i := range marks {
		var right, wrong string
		require.NoError(w, w.db.Pool.QueryRow(w.ctx, `SELECT q.correct_choice_id, (SELECT c->>'id' FROM question_translations t, jsonb_array_elements(t.choices) c
		       WHERE t.question_id = q.id AND t.locale = 'ru' AND c->>'id' <> q.correct_choice_id LIMIT 1)
		       FROM questions q WHERE q.public_id = $1`, b.QuestionIDs[i]).Scan(&right, &wrong))
		choice := wrong
		if marks[i] == '1' {
			choice = right
		}
		res, err := w.uc.Answer(w.ctx, user, id, usecase.BattleAnswerRequest{Index: i, ChoiceID: choice})
		require.NoError(w, err)
		assert.Equal(w, marks[i:i+1], res.Mark)
		assert.Equal(w, right, res.CorrectChoiceID)
		v = res.Battle
	}
	return v
}

func TestTwoSearchersMeetAndPlay(t *testing.T) {
	w := newBattleWorld(t)
	a, b := w.user("Aziz", "telegram"), w.user("Jasur", "telegram")

	first := w.create(a, domain.BattleRandom)
	assert.Equal(t, domain.BattleWaiting, first.Status)
	assert.Empty(t, first.Questions)
	second := w.create(b, domain.BattleRandom)
	require.Equal(t, first.ID, second.ID)
	assert.Equal(t, domain.BattlePlaying, second.Status)
	assert.Equal(t, "Aziz", second.Rival.Name)
	require.Len(t, second.Questions, domain.BattleQuestions)
	for _, q := range second.Questions {
		assert.Empty(t, q.CorrectChoiceID)
		assert.Empty(t, q.Explanation)
		assert.NotEmpty(t, q.Choices)
	}
	assert.Positive(t, second.StartsInMs)
	_, err := w.uc.Answer(w.ctx, b, first.ID, usecase.BattleAnswerRequest{Index: 0, ChoiceID: "x"})
	assert.ErrorIs(t, err, usecase.ErrBattleAnswer)

	w.begin(first.ID)
	_, err = w.uc.Review(w.ctx, a, first.ID, domain.LocaleRu)
	assert.ErrorIs(t, err, usecase.ErrBattleNotFound, "no answers before the end")
	v := w.play(a, first.ID, "1111111100")
	assert.True(t, v.Me.Finished)
	assert.Equal(t, domain.BattlePlaying, v.Status)
	v = w.play(b, first.ID, "111111")
	assert.Equal(t, 6, w.get(a, first.ID).Rival.Answered)
	assert.Empty(t, w.get(a, first.ID).Rival.Marks, "the rival's marks are hidden until the end")
	// The same answer sent again, now another one: the first stays.
	res, err := w.uc.Answer(w.ctx, b, first.ID, usecase.BattleAnswerRequest{Index: 5})
	require.NoError(t, err)
	assert.Equal(t, "1", res.Mark)
	assert.Equal(t, 6, res.Battle.Me.Answered)
	assert.Equal(t, v.Me.Marks, res.Battle.Me.Marks)

	// The last four are not answered.
	w.leave(b, first.ID, false)
	assert.Equal(t, domain.BattlePlaying, w.get(b, first.ID).Status, "withdrawing a search does not give a battle up")
	w.leave(b, first.ID, true)
	v = w.get(a, first.ID)
	assert.Equal(t, domain.BattleFinished, v.Status)
	assert.Equal(t, domain.BattleWin, v.Me.Outcome)
	assert.Equal(t, 3, v.Me.Points)
	assert.Equal(t, "111111", v.Rival.Marks)

	// Answers count like any practice, once, and do not wait to be gone on with.
	for user, want := range map[int64]int{a: 10, b: 6} {
		var sessions, answered int
		require.NoError(t, w.db.Pool.QueryRow(w.ctx, `SELECT COUNT(DISTINCT ps.id), COUNT(psq.is_correct) FROM practice_sessions ps
		       JOIN practice_session_questions psq ON psq.session_id = ps.id WHERE ps.user_id = $1 AND ps.mode = 'battle' AND ps.status = 'completed'`, user).Scan(&sessions, &answered))
		assert.Equal(t, 1, sessions)
		assert.Equal(t, want, answered)
	}
	var mistakes int
	require.NoError(t, w.db.Pool.QueryRow(w.ctx, `SELECT COUNT(*) FROM user_mistakes WHERE user_id = $1`, a).Scan(&mistakes))
	assert.Equal(t, 2, mistakes)

	items, err := w.uc.Review(w.ctx, a, first.ID, domain.LocaleRu)
	require.NoError(t, err)
	require.Len(t, items, 10)
	assert.Equal(t, items[0].Question.CorrectChoiceID, items[0].Choice)
	assert.Equal(t, items[0].Choice, items[0].RivalChoice)
	assert.NotEqual(t, items[9].Question.CorrectChoiceID, items[9].Choice)
	assert.Empty(t, items[9].RivalChoice)

	home, err := w.uc.Home(w.ctx, a)
	require.NoError(t, err)
	assert.Equal(t, domain.BattleStats{Points: 3, Wins: 1, Battles: 1}, home.BattleStats)
	assert.Positive(t, home.Place)
	assert.Empty(t, home.Current)
	require.NotNil(t, home.Last)
	assert.Equal(t, "Jasur", home.Last.Rival)
	past, err := w.uc.History(w.ctx, b)
	require.NoError(t, err)
	require.Len(t, past, 1)
	assert.Equal(t, []any{"Aziz", 6, 8, domain.BattleLose}, []any{past[0].Rival, past[0].Right, past[0].RivalRight, past[0].Outcome})
	stranger := w.user("Begona", "telegram")
	_, err = w.uc.Get(w.ctx, stranger, first.ID, domain.LocaleRu, false)
	assert.ErrorIs(t, err, usecase.ErrBattleNotFound)
}

func TestSearchersAtTheSameMoment(t *testing.T) {
	w := newBattleWorld(t)
	const n = 12
	got := make(chan string, n)
	users := make([]int64, n)
	for i := range users {
		users[i] = w.user(string(rune('A'+i)), "telegram")
	}
	for _, u := range users {
		go func() {
			v, err := w.uc.Create(w.ctx, u, usecase.CreateBattleRequest{PackID: battlePack, Kind: domain.BattleRandom})
			if err != nil {
				got <- err.Error()
				return
			}
			got <- v.ID
		}()
	}
	count := map[string]int{}
	for range users {
		id := <-got
		require.True(t, strings.HasPrefix(id, domain.BattlePrefix), id)
		count[id]++
	}
	for id, c := range count {
		assert.LessOrEqual(t, c, 2, id)
	}
}

func TestFriendByLinkAndRematch(t *testing.T) {
	w := newBattleWorld(t)
	a, b, c := w.user("Aziz", "telegram"), w.user("Jasur", "telegram"), w.user("Laylo", "guest")
	_, err := w.db.Pool.Exec(w.ctx, `INSERT INTO bot_users (telegram_id, user_id, chat_id, language_code) VALUES (-101, $1, -101, 'ru'), (-102, $2, -102, 'uz')`, a, b)
	require.NoError(t, err)

	call := w.create(a, domain.BattleFriend)
	// Aziz has closed the app.
	_, err = w.db.Pool.Exec(w.ctx, `UPDATE battle_players SET seen_at = NOW() - INTERVAL '1 minute' WHERE user_id = $1`, a)
	require.NoError(t, err)
	v, err := w.uc.Join(w.ctx, b, call.ID, domain.LocaleRu)
	require.NoError(t, err)
	assert.Equal(t, domain.BattleWaiting, v.Status)
	require.Len(t, *w.calls, 1)
	assert.Equal(t, usecase.BattleCall{ChatID: -101, Locale: domain.LocaleUzLatn, TelegramLang: "ru", BattleID: call.ID, Rival: "Jasur"}, (*w.calls)[0])
	_, err = w.uc.Join(w.ctx, b, call.ID, domain.LocaleRu)
	require.NoError(t, err)
	assert.Len(t, *w.calls, 1, "written to once")
	_, err = w.uc.Join(w.ctx, c, call.ID, domain.LocaleRu)
	assert.ErrorIs(t, err, usecase.ErrBattleClosed)

	assert.Equal(t, domain.BattlePlaying, w.get(a, call.ID).Status)
	home, err := w.uc.Home(w.ctx, a)
	require.NoError(t, err)
	assert.Equal(t, call.ID, home.Current)
	w.begin(call.ID)
	w.play(a, call.ID, "1010101010")
	v = w.play(b, call.ID, "0101010101")
	assert.Equal(t, domain.BattleFinished, v.Status)

	again, err := w.uc.Rematch(w.ctx, b, call.ID, domain.LocaleRu)
	require.NoError(t, err)
	assert.Equal(t, domain.BattleWaiting, again.Status)
	assert.Equal(t, again.ID, w.get(a, call.ID).Rematch)
	same, err := w.uc.Rematch(w.ctx, a, call.ID, domain.LocaleRu)
	require.NoError(t, err)
	assert.Equal(t, again.ID, same.ID)
	assert.Equal(t, domain.BattlePlaying, same.Status)
	assert.Len(t, *w.calls, 1, "Aziz was there")

	// One withdrawn does not stand in the way of another.
	w.begin(again.ID)
	w.play(a, again.ID, "1111111111")
	w.play(b, again.ID, "1111111111")
	x, err := w.uc.Rematch(w.ctx, a, again.ID, domain.LocaleRu)
	require.NoError(t, err)
	sent, err := w.uc.CallRival(w.ctx, a, x.ID)
	require.NoError(t, err)
	assert.True(t, sent)
	require.Len(t, *w.calls, 2)
	assert.True(t, (*w.calls)[1].Rematch)
	w.leave(a, x.ID, false)
	_, err = w.uc.Join(w.ctx, b, x.ID, domain.LocaleRu)
	assert.ErrorIs(t, err, usecase.ErrBattleClosed)
	y, err := w.uc.Rematch(w.ctx, b, again.ID, domain.LocaleRu)
	require.NoError(t, err)
	assert.NotEqual(t, x.ID, y.ID)
}

func TestSoloGameWaitsForLaterRivals(t *testing.T) {
	w := newBattleWorld(t)
	a, b := w.user("Aziz", "telegram"), w.user("Jasur", "telegram")
	solo := w.create(a, domain.BattleSolo)
	assert.Equal(t, domain.BattlePlaying, solo.Status)
	assert.Nil(t, solo.Rival)
	w.begin(solo.ID)
	v := w.play(a, solo.ID, "1111100000")
	assert.Equal(t, domain.BattleFinished, v.Status)
	assert.Equal(t, domain.BattleAlone, v.Me.Outcome)

	var player int64
	require.NoError(t, w.db.Pool.QueryRow(w.ctx, `SELECT id FROM battle_players WHERE user_id = $1`, a).Scan(&player))
	_, own, err := w.repo.Replay(w.ctx, a, battlePack, player)
	require.NoError(t, err)
	assert.Nil(t, own, "not against oneself")
	offer, err := w.uc.Offer(w.ctx, b, battlePack)
	require.NoError(t, err)
	require.NotNil(t, offer)

	game, err := w.uc.Create(w.ctx, b, usecase.CreateBattleRequest{PackID: battlePack, Kind: domain.BattleReplay, Replay: player, Locale: domain.LocaleUzCyrl})
	require.NoError(t, err)
	assert.True(t, game.Rival.Replay)
	assert.Equal(t, "Aziz", game.Rival.Name)
	assert.NotNil(t, game.Rival.PlayedAt)
	assert.Empty(t, game.Rival.Marks)
	w.begin(game.ID)
	v = w.play(b, game.ID, "1111110000")
	assert.Equal(t, domain.BattleWin, v.Me.Outcome)
	assert.Equal(t, 5, v.Rival.Right)
	assert.Equal(t, 0, v.Rival.Points)
	_, err = w.uc.Rematch(w.ctx, b, game.ID, domain.LocaleRu)
	assert.ErrorIs(t, err, usecase.ErrBattleClosed)
	_, err = w.uc.Create(w.ctx, b, usecase.CreateBattleRequest{PackID: battlePack, Kind: domain.BattleReplay, Replay: player})
	assert.ErrorIs(t, err, usecase.ErrNoReplay, "the questions are known by now")
	// Aziz was not there: nothing has changed for him.
	home, err := w.uc.Home(w.ctx, a)
	require.NoError(t, err)
	assert.Equal(t, domain.BattleStats{}, home.BattleStats)
}

func TestPointsWithOneRivalAreLimited(t *testing.T) {
	w := newBattleWorld(t)
	a, b := w.user("Aziz", "telegram"), w.user("Jasur", "telegram")
	for i := range domain.BattlesPerRival + 1 {
		v := w.create(a, domain.BattleFriend)
		_, err := w.uc.Join(w.ctx, b, v.ID, domain.LocaleRu)
		require.NoError(t, err)
		w.begin(v.ID)
		w.play(a, v.ID, "1")
		w.leave(b, v.ID, true)
		w.play2(a, v.ID)
		want := domain.BattlePointsWin
		if i == domain.BattlesPerRival {
			want = 0
		}
		assert.Equal(t, want, w.get(a, v.ID).Me.Points, i)
	}
}

// play2 lets the time run out for the rest of the questions.
func (w *battleWorld) play2(user int64, id string) {
	w.Helper()
	_, err := w.db.Pool.Exec(w.ctx, `UPDATE battles SET started_at = NOW() - INTERVAL '1 hour' WHERE public_id = $1`, id)
	require.NoError(w, err)
	w.get(user, id)
}

func TestSweepEndsWhatIsLeft(t *testing.T) {
	w := newBattleWorld(t)
	a, b := w.user("Aziz", "telegram"), w.user("Jasur", "telegram")
	v := w.create(a, domain.BattleRandom)
	_, err := w.uc.Create(w.ctx, b, usecase.CreateBattleRequest{PackID: battlePack, Kind: domain.BattleRandom})
	require.NoError(t, err)
	w.begin(v.ID)
	w.play(a, v.ID, "11")
	long := time.Now().Add(-time.Hour)
	_, err = w.db.Pool.Exec(w.ctx, `UPDATE battles SET started_at = $2 WHERE public_id = $1`, v.ID, long)
	require.NoError(t, err)
	_, err = w.db.Pool.Exec(w.ctx, `UPDATE battle_players SET seen_at = $2 WHERE user_id = $1 OR user_id = $3`, a, long, b)
	require.NoError(t, err)
	require.NoError(t, w.uc.Sweep(w.ctx))
	got, err := w.repo.Get(w.ctx, v.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.BattleFinished, got.Status)
	me, rival := got.Of(a)
	assert.Equal(t, "11--------", me.Marks)
	assert.Equal(t, domain.BattleWin, me.Outcome)
	assert.Equal(t, 0, rival.Points)
}
