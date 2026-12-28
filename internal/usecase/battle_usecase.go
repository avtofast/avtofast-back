package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/id"
)

var (
	// ErrBattleNotFound: no such battle, or it is other learners'.
	ErrBattleNotFound = errors.New("battle not found")
	// ErrBattleClosed: the call was withdrawn, answered by somebody else, or is
	// too old.
	ErrBattleClosed = errors.New("this battle is no longer open")
	ErrBattleAnswer = errors.New("this question is not open")
	// ErrNoReplay: no recorded game is left for this learner.
	ErrNoReplay    = errors.New("no earlier game to play against")
	ErrNoQuestions = errors.New("no questions available")
)

// BattleCaller writes to a learner who is awaited in a battle.
type BattleCaller interface {
	CallToBattle(ctx context.Context, call BattleCall) error
}

type BattleCall struct {
	ChatID               int64
	Locale, TelegramLang string
	BattleID, Rival      string
	Rematch              bool
}

type BattleUsecase struct {
	repo     domain.BattleRepository
	content  domain.ContentRepository
	practice domain.PracticeRepository
	mistakes domain.MistakeRepository
	dash     domain.DashboardRepository
	users    domain.UserRepository
	sessions *PracticeUsecase
	caller   BattleCaller
	now      func() time.Time
}

func NewBattleUsecase(repo domain.BattleRepository, content domain.ContentRepository, practice domain.PracticeRepository,
	mistakes domain.MistakeRepository, dash domain.DashboardRepository, users domain.UserRepository, sessions *PracticeUsecase, caller BattleCaller) *BattleUsecase {
	return &BattleUsecase{repo: repo, content: content, practice: practice, mistakes: mistakes, dash: dash, users: users,
		sessions: sessions, caller: caller, now: time.Now}
}

// BattleSide is one player as the app shows them. What the rival has right
// stays hidden until the battle is over.
type BattleSide struct {
	// Name is empty for a guest.
	Name     string     `json:"name"`
	Replay   bool       `json:"replay,omitempty"`
	PlayedAt *time.Time `json:"playedAt,omitempty"`
	Here     bool       `json:"here"`
	Answered int        `json:"answered"`
	Finished bool       `json:"finished"`
	Left     bool       `json:"left,omitempty"`
	Marks    string     `json:"marks,omitempty"`
	Right    int        `json:"right"`
	TimeMs   int64      `json:"timeMs,omitempty"`
	Outcome  string     `json:"outcome,omitempty"`
	Points   int        `json:"points"`
}

type BattleView struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Total  int    `json:"total"`
	// StartsInMs is the time left to the first question.
	StartsInMs int64 `json:"startsInMs"`
	// OpenMs is how long the learner's current question has been open: less
	// than zero while the answer to the one before is still shown.
	OpenMs int64       `json:"openMs"`
	Me     BattleSide  `json:"me"`
	Rival  *BattleSide `json:"rival,omitempty"`
	// Rematch is the battle the rival asks for after this one.
	Rematch   string                         `json:"rematch,omitempty"`
	Questions []domain.ClientQuestionPayload `json:"questions,omitempty"`
}

func side(p *domain.BattlePlayer, b *domain.Battle, now time.Time, open bool) BattleSide {
	s := BattleSide{Name: p.Name, Replay: p.Replay, PlayedAt: p.PlayedAt, Here: p.Here(now), Left: p.Left, Answered: p.AnsweredBy(b.StartedAt, now)}
	s.Finished = p.FinishedAt != nil || s.Answered >= len(b.QuestionIDs)
	if open {
		s.Marks, s.Right, s.TimeMs = p.Marks, p.Right(), p.Spent().Milliseconds()
		s.Outcome, s.Points = p.Outcome, p.Points
	}
	return s
}

func (u *BattleUsecase) view(ctx context.Context, b *domain.Battle, userID int64, locale string, withQuestions bool) (*BattleView, error) {
	now := u.now()
	me, rival := b.Of(userID)
	if me == nil {
		return nil, ErrBattleNotFound
	}
	v := &BattleView{ID: b.PublicID, Kind: b.Kind, Status: b.Status, Total: len(b.QuestionIDs), Me: side(me, b, now, true), Rematch: b.Rematch}
	if rival != nil {
		s := side(rival, b, now, b.Status == domain.BattleFinished)
		v.Rival = &s
	}
	if b.StartedAt != nil {
		v.StartsInMs = max(0, b.StartedAt.Sub(now).Milliseconds())
		v.OpenMs = now.Sub(me.Opened(*b.StartedAt)).Milliseconds()
	}
	// Not before the start: a search may still find another battle.
	if withQuestions && b.Status == domain.BattlePlaying {
		questions, err := u.questions(ctx, b)
		if err != nil {
			return nil, err
		}
		for _, q := range questions {
			v.Questions = append(v.Questions, q.ToExamPayload(locale))
		}
	}
	return v, nil
}

func (u *BattleUsecase) questions(ctx context.Context, b *domain.Battle) ([]*domain.Question, error) {
	list, err := u.content.GetQuestionsByIDs(ctx, b.QuestionIDs)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*domain.Question, len(list))
	for _, q := range list {
		byID[q.PublicID] = q
	}
	out := make([]*domain.Question, 0, len(list))
	for _, id := range b.QuestionIDs {
		if q := byID[id]; q != nil {
			out = append(out, q)
		}
	}
	return out, nil
}

// BattleHome is the first screen of the section.
type BattleHome struct {
	domain.BattleStats
	Level string `json:"level"`
	// Current is a battle still being played, to go back to.
	Current string `json:"current,omitempty"`
	// Place is the learner's place this week; 0 without points.
	Place int `json:"place"`
	// Last is the last battle, if any.
	Last *BattlePast `json:"last,omitempty"`
}

func (u *BattleUsecase) Home(ctx context.Context, userID int64) (*BattleHome, error) {
	stats, err := u.repo.Stats(ctx, userID)
	if err != nil {
		return nil, err
	}
	home := &BattleHome{BattleStats: stats, Level: domain.BattleLevel(stats.Points)}
	if home.Current, err = u.repo.Current(ctx, userID); err != nil {
		return nil, err
	}
	_, mine, err := u.repo.Ranking(ctx, userID, periodStart(u.now(), false), 0)
	if err != nil {
		return nil, err
	}
	if mine != nil {
		home.Place = mine.Place
	}
	last, err := u.history(ctx, userID, 1)
	if err != nil {
		return nil, err
	}
	if len(last) > 0 {
		home.Last = &last[0]
	}
	return home, nil
}

// periodStart is when this week (from Monday) or this month began for the
// learners.
func periodStart(now time.Time, month bool) time.Time {
	d := now.In(domain.LearnerZone)
	if month {
		return time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, domain.LearnerZone)
	}
	return time.Date(d.Year(), d.Month(), d.Day()-(int(d.Weekday())+6)%7, 0, 0, 0, 0, domain.LearnerZone)
}

type CreateBattleRequest struct {
	PackID string `json:"packId"`
	Kind   string `json:"kind"`
	Locale string `json:"locale"`
	// Replay is the offered game to play against.
	Replay int64 `json:"replayId"`
}

func (u *BattleUsecase) Create(ctx context.Context, userID int64, req CreateBattleRequest) (*BattleView, error) {
	now := u.now()
	if err := u.repo.DropWaiting(ctx, userID); err != nil {
		return nil, err
	}
	b := &domain.Battle{Kind: req.Kind, Status: domain.BattleWaiting, PackID: req.PackID, CreatedAt: now,
		Players: []*domain.BattlePlayer{{UserID: userID, SeenAt: &now}}}
	switch req.Kind {
	case domain.BattleRandom:
		joined, err := u.repo.JoinRandom(ctx, userID, req.PackID, now)
		if err != nil {
			return nil, err
		}
		if joined != "" {
			return u.Get(ctx, userID, joined, req.Locale, true)
		}
	case domain.BattleReplay:
		from, p, err := u.repo.Replay(ctx, userID, req.PackID, req.Replay)
		if err != nil {
			return nil, err
		}
		if p == nil {
			return nil, ErrNoReplay
		}
		b.QuestionIDs = from.QuestionIDs
		b.Players = append(b.Players, &domain.BattlePlayer{UserID: p.UserID, ReplayOf: &p.ID, Replay: true,
			Marks: p.Marks, Choices: p.Choices, Times: p.Times})
		b.Start(now)
	case domain.BattleSolo:
		b.Start(now)
	case domain.BattleFriend:
	default:
		return nil, errors.New("unknown kind of battle")
	}
	if err := u.create(ctx, b); err != nil {
		return nil, err
	}
	return u.Get(ctx, userID, b.PublicID, req.Locale, true)
}

func (u *BattleUsecase) create(ctx context.Context, b *domain.Battle) error {
	b.PublicID = id.New(domain.BattlePrefix)
	if b.QuestionIDs == nil {
		var err error
		if b.QuestionIDs, err = u.repo.Questions(ctx, b.PackID, domain.BattleQuestions); err != nil {
			return err
		}
		if len(b.QuestionIDs) == 0 {
			return ErrNoQuestions
		}
	}
	created, err := u.repo.Create(ctx, b)
	if err == nil && !created {
		return ErrBattleClosed
	}
	return err
}

// Get is asked again and again while a battle is on the screen: it shows that
// the learner is there, and moves the battle on.
func (u *BattleUsecase) Get(ctx context.Context, userID int64, publicID, locale string, withQuestions bool) (*BattleView, error) {
	b, err := u.repo.Get(ctx, publicID)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, ErrBattleNotFound
	}
	me, _ := b.Of(userID)
	if me == nil {
		return nil, ErrBattleNotFound
	}
	if b.Status == domain.BattleWaiting || b.Status == domain.BattlePlaying {
		now := u.now()
		if err := u.repo.Seen(ctx, me.ID, now); err != nil {
			return nil, err
		}
		me.SeenAt = &now
		if b.Advance(now) {
			if b, err = u.advance(ctx, publicID); err != nil {
				return nil, err
			}
		}
	}
	return u.view(ctx, b, userID, locale, withQuestions)
}

// advance moves the battle on in the database, and counts the answers of those
// who are done.
func (u *BattleUsecase) advance(ctx context.Context, publicID string) (*domain.Battle, error) {
	return u.change(ctx, publicID, func(b *domain.Battle, now time.Time) (bool, error) { return false, nil })
}

func (u *BattleUsecase) change(ctx context.Context, publicID string, fn func(b *domain.Battle, now time.Time) (bool, error)) (*domain.Battle, error) {
	b, err := u.repo.Change(ctx, publicID, func(b *domain.Battle) (bool, error) {
		now := u.now()
		before := b.Advance(now)
		changed, err := fn(b, now)
		if err != nil {
			return false, err
		}
		after := b.Advance(now)
		if b.Status == domain.BattleFinished && (before || after) {
			if err := u.capPoints(ctx, b, now); err != nil {
				return false, err
			}
		}
		return before || changed || after, nil
	})
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, ErrBattleNotFound
	}
	for _, p := range b.Players {
		if p.FinishedAt != nil && !p.Replay {
			if err := u.credit(ctx, b, p); err != nil {
				return nil, err
			}
		}
	}
	return b, nil
}

func (u *BattleUsecase) capPoints(ctx context.Context, b *domain.Battle, now time.Time) error {
	if len(b.Players) != 2 || b.Players[0].Replay || b.Players[1].Replay {
		return nil
	}
	d := now.In(domain.LearnerZone)
	today := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, domain.LearnerZone)
	for i, p := range b.Players {
		if p.Points == 0 {
			continue
		}
		n, err := u.repo.ScoredWith(ctx, p.UserID, b.Players[1-i].UserID, today)
		if err != nil {
			return err
		}
		if n >= domain.BattlesPerRival {
			p.Points = 0
		}
	}
	return nil
}

// credit counts a player's answers like any other practice: a session of its
// own, mistakes to come back to, XP and the streak. What ran out of time was
// not answered, and is not counted.
func (u *BattleUsecase) credit(ctx context.Context, b *domain.Battle, p *domain.BattlePlayer) error {
	if first, err := u.repo.Credit(ctx, p.ID); err != nil || !first {
		return err
	}
	questions, err := u.questions(ctx, b)
	if err != nil || len(questions) != len(b.QuestionIDs) {
		return err
	}
	pack, err := u.content.GetPackByID(ctx, b.PackID)
	if err != nil || pack == nil {
		return err
	}
	locale := domain.LocaleUzLatn
	if prefs, err := u.users.GetPreferences(ctx, p.UserID); err == nil && prefs != nil && prefs.Locale != "" {
		locale = prefs.Locale
	}
	s := &domain.PracticeSession{PublicID: id.New(id.PrefixPractice), UserID: p.UserID, Mode: domain.PracticeModeBattle, PackID: b.PackID,
		PackVersion: pack.Version, Locale: locale, Status: domain.ExamStatusInProgress, CreatedAt: u.now().UTC()}
	var at []int
	for i := range p.Marks {
		if p.Marks[i] != domain.MarkTimeout {
			s.Questions = append(s.Questions, questions[i])
			at = append(at, i)
		}
	}
	if len(at) == 0 {
		return nil
	}
	s.TotalQuestions = len(at)
	if err := u.practice.CreateSession(ctx, s); err != nil {
		return err
	}
	for _, i := range at {
		right := p.Marks[i] == domain.MarkRight
		if err := u.practice.SaveAnswer(ctx, s.ID, questions[i].ID, p.Choices[i], right, p.Times[i], u.now().UTC()); err != nil {
			return err
		}
		if err := u.mistakes.UpsertMistake(ctx, p.UserID, questions[i].ID, right); err != nil {
			return err
		}
	}
	if err := u.dash.TouchStreak(ctx, p.UserID); err != nil {
		return err
	}
	_, err = u.sessions.CompleteSession(ctx, p.UserID, s.PublicID)
	return err
}

// Join answers a friend's call. Whoever is awaited is written to.
func (u *BattleUsecase) Join(ctx context.Context, userID int64, publicID, locale string) (*BattleView, error) {
	b, err := u.change(ctx, publicID, func(b *domain.Battle, now time.Time) (bool, error) {
		me, _ := b.Of(userID)
		if me != nil {
			me.SeenAt = &now
			return true, nil
		}
		if b.Kind != domain.BattleFriend {
			return false, ErrBattleNotFound
		}
		if b.Status != domain.BattleWaiting || len(b.Players) != 1 {
			return false, ErrBattleClosed
		}
		b.Players = append(b.Players, &domain.BattlePlayer{UserID: userID, SeenAt: &now})
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	if b.Status == domain.BattleCancelled {
		return nil, ErrBattleClosed
	}
	// Names are not known to a side that has just been added.
	if b, err = u.repo.Get(ctx, publicID); err != nil || b == nil {
		return nil, err
	}
	u.call(ctx, b, userID, false)
	return u.view(ctx, b, userID, locale, true)
}

// callAgain is how soon the same learner is written to about a battle again.
const callAgain = 10 * time.Minute

// call writes to the rival who is awaited but is not looking at the battle.
func (u *BattleUsecase) call(ctx context.Context, b *domain.Battle, userID int64, rematch bool) bool {
	now := u.now()
	me, rival := b.Of(userID)
	if u.caller == nil || b.Status != domain.BattleWaiting || me == nil || rival == nil || rival.Here(now) ||
		(rival.CalledAt != nil && now.Sub(*rival.CalledAt) < callAgain) {
		return false
	}
	chat, locale, lang, err := u.repo.Chat(ctx, rival.UserID)
	if err != nil || chat == 0 {
		return false
	}
	if u.caller.CallToBattle(ctx, BattleCall{ChatID: chat, Locale: locale, TelegramLang: lang, BattleID: b.PublicID, Rival: me.Name, Rematch: rematch}) != nil {
		return false
	}
	_, _ = u.repo.Change(ctx, b.PublicID, func(b *domain.Battle) (bool, error) {
		if _, rival := b.Of(userID); rival != nil {
			rival.CalledAt = &now
		}
		return true, nil
	})
	return true
}

// Rematch asks the same rival to play again, or takes up the rival's asking.
func (u *BattleUsecase) Rematch(ctx context.Context, userID int64, publicID, locale string) (*BattleView, error) {
	last, err := u.repo.Get(ctx, publicID)
	if err != nil {
		return nil, err
	}
	if last == nil {
		return nil, ErrBattleNotFound
	}
	me, rival := last.Of(userID)
	if me == nil {
		return nil, ErrBattleNotFound
	}
	if rival == nil || rival.Replay || last.Status != domain.BattleFinished {
		return nil, ErrBattleClosed
	}
	if last.Rematch != "" {
		return u.Join(ctx, userID, last.Rematch, locale)
	}
	now := u.now()
	b := &domain.Battle{Kind: domain.BattleFriend, Status: domain.BattleWaiting, PackID: last.PackID, RematchOf: &last.ID, CreatedAt: now,
		Players: []*domain.BattlePlayer{{UserID: userID, SeenAt: &now}, {UserID: rival.UserID}}}
	err = u.create(ctx, b)
	if errors.Is(err, ErrBattleClosed) {
		// The rival was the quicker to ask.
		if last, err = u.repo.Get(ctx, publicID); err != nil {
			return nil, err
		}
		if last.Rematch == "" {
			return nil, ErrBattleClosed
		}
		return u.Join(ctx, userID, last.Rematch, locale)
	}
	if err != nil {
		return nil, err
	}
	return u.Get(ctx, userID, b.PublicID, locale, false)
}

// CallRival writes to a rival who has not come to the rematch by themselves,
// and says whether the message was sent.
func (u *BattleUsecase) CallRival(ctx context.Context, userID int64, publicID string) (bool, error) {
	b, err := u.repo.Get(ctx, publicID)
	if err != nil {
		return false, err
	}
	if b == nil {
		return false, ErrBattleNotFound
	}
	if me, _ := b.Of(userID); me == nil {
		return false, ErrBattleNotFound
	}
	return u.call(ctx, b, userID, true), nil
}

type BattleAnswerRequest struct {
	Index    int    `json:"index"`
	ChoiceID string `json:"choiceId"`
	Locale   string `json:"locale"`
}

type BattleAnswerResult struct {
	Mark            string      `json:"mark"`
	CorrectChoiceID string      `json:"correctChoiceId"`
	Battle          *BattleView `json:"battle"`
}

// Answer puts down the answer to the learner's current question; an empty
// choice is time run out. Sending the same answer again changes nothing.
func (u *BattleUsecase) Answer(ctx context.Context, userID int64, publicID string, req BattleAnswerRequest) (*BattleAnswerResult, error) {
	b, err := u.repo.Get(ctx, publicID)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, ErrBattleNotFound
	}
	if me, _ := b.Of(userID); me == nil {
		return nil, ErrBattleNotFound
	}
	if req.Index < 0 || req.Index >= len(b.QuestionIDs) {
		return nil, ErrBattleAnswer
	}
	q, err := u.content.GetQuestionByID(ctx, b.QuestionIDs[req.Index])
	if err != nil {
		return nil, err
	}
	if q == nil {
		return nil, ErrBattleAnswer
	}
	if req.ChoiceID != "" && !hasChoice(q, req.ChoiceID) {
		return nil, ErrBattleAnswer
	}
	b, err = u.change(ctx, publicID, func(b *domain.Battle, now time.Time) (bool, error) {
		me, _ := b.Of(userID)
		me.SeenAt = &now
		if req.Index < len(me.Marks) {
			return true, nil
		}
		if b.Status != domain.BattlePlaying || me.FinishedAt != nil || req.Index != len(me.Marks) || now.Before(*b.StartedAt) {
			return false, ErrBattleAnswer
		}
		mark, took := byte(domain.MarkWrong), now.Sub(me.Opened(*b.StartedAt))
		switch req.ChoiceID {
		case "":
			mark, took = domain.MarkTimeout, domain.BattleAnswerTime
		case q.CorrectChoiceID:
			mark = domain.MarkRight
		}
		me.Mark(mark, req.ChoiceID, took, len(b.QuestionIDs), now)
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	v, err := u.view(ctx, b, userID, req.Locale, false)
	if err != nil {
		return nil, err
	}
	return &BattleAnswerResult{Mark: v.Me.Marks[req.Index : req.Index+1], CorrectChoiceID: q.CorrectChoiceID, Battle: v}, nil
}

func hasChoice(q *domain.Question, choiceID string) bool {
	for _, c := range q.Translation(domain.LocaleUzLatn).Choices {
		if c.ID == choiceID {
			return true
		}
	}
	return false
}

// Leave withdraws a search or a call, or gives up a battle. Giving up is asked
// for in so many words: a rival may be found just as the search is withdrawn,
// and then the battle, returned here, goes on.
func (u *BattleUsecase) Leave(ctx context.Context, userID int64, publicID, locale string, giveUp bool) (*BattleView, error) {
	b, err := u.change(ctx, publicID, func(b *domain.Battle, now time.Time) (bool, error) {
		me, _ := b.Of(userID)
		if me == nil {
			return false, ErrBattleNotFound
		}
		switch {
		case b.Status == domain.BattleWaiting:
			b.Status = domain.BattleCancelled
		case b.Status == domain.BattlePlaying && me.FinishedAt == nil && giveUp:
			me.Left, me.FinishedAt = true, &now
		default:
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return u.view(ctx, b, userID, locale, true)
}

type BattleReviewItem struct {
	Question domain.ClientQuestionPayload `json:"question"`
	// Choice is empty when the time ran out.
	Choice      string `json:"choice"`
	RivalChoice string `json:"rivalChoice,omitempty"`
}

// Review gives the questions with the right answers and explanations, once the
// learner is done with them.
func (u *BattleUsecase) Review(ctx context.Context, userID int64, publicID, locale string) ([]BattleReviewItem, error) {
	b, err := u.repo.Get(ctx, publicID)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, ErrBattleNotFound
	}
	me, rival := b.Of(userID)
	if me == nil || me.FinishedAt == nil {
		return nil, ErrBattleNotFound
	}
	questions, err := u.questions(ctx, b)
	if err != nil {
		return nil, err
	}
	payloads := make([]domain.ClientQuestionPayload, len(questions))
	for i, q := range questions {
		payloads[i] = q.ToClientPayload(locale)
	}
	u.sessions.addExplainers(ctx, userID, locale, payloads)
	at := make(map[string]int, len(b.QuestionIDs))
	for i, id := range b.QuestionIDs {
		at[id] = i
	}
	items := make([]BattleReviewItem, len(payloads))
	for n, q := range payloads {
		items[n].Question = q
		if i := at[q.ID]; i < len(me.Choices) {
			items[n].Choice = me.Choices[i]
		}
		if i := at[q.ID]; rival != nil && b.Status == domain.BattleFinished && i < len(rival.Choices) {
			items[n].RivalChoice = rival.Choices[i]
		}
	}
	return items, nil
}

// BattleOffer is a game played earlier that the learner can play against.
type BattleOffer struct {
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	PlayedAt *time.Time `json:"playedAt"`
}

func (u *BattleUsecase) Offer(ctx context.Context, userID int64, packID string) (*BattleOffer, error) {
	_, p, err := u.repo.Replay(ctx, userID, packID, 0)
	if err != nil || p == nil {
		return nil, err
	}
	return &BattleOffer{ID: p.ID, Name: p.Name, PlayedAt: p.FinishedAt}, nil
}

type BattleRanking struct {
	Items []domain.BattleRank `json:"items"`
	Me    *domain.BattleRank  `json:"me,omitempty"`
}

const rankingSize = 50

func (u *BattleUsecase) Ranking(ctx context.Context, userID int64, month bool) (*BattleRanking, error) {
	items, me, err := u.repo.Ranking(ctx, userID, periodStart(u.now(), month), rankingSize)
	if err != nil {
		return nil, err
	}
	return &BattleRanking{Items: items, Me: me}, nil
}

type BattlePast struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	FinishedAt *time.Time `json:"finishedAt"`
	Rival      string     `json:"rival"`
	Right      int        `json:"right"`
	RivalRight int        `json:"rivalRight"`
	Outcome    string     `json:"outcome"`
	Points     int        `json:"points"`
}

const historySize = 50

func (u *BattleUsecase) History(ctx context.Context, userID int64) ([]BattlePast, error) {
	return u.history(ctx, userID, historySize)
}

func (u *BattleUsecase) history(ctx context.Context, userID int64, limit int) ([]BattlePast, error) {
	list, err := u.repo.History(ctx, userID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]BattlePast, 0, len(list))
	for _, b := range list {
		me, rival := b.Of(userID)
		if me == nil {
			continue
		}
		x := BattlePast{ID: b.PublicID, Kind: b.Kind, FinishedAt: b.FinishedAt, Right: me.Right(), Outcome: me.Outcome, Points: me.Points}
		if rival != nil {
			x.Rival, x.RivalRight = rival.Name, rival.Right()
		}
		out = append(out, x)
	}
	return out, nil
}

// Sweep ends the battles nobody is looking at any more.
func (u *BattleUsecase) Sweep(ctx context.Context) error {
	ids, err := u.repo.Stale(ctx, u.now())
	if err != nil {
		return err
	}
	var failed error
	for _, id := range ids {
		if _, err := u.advance(ctx, id); err != nil {
			failed = err
		}
	}
	return failed
}
