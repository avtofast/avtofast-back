package domain

import (
	"context"
	"strings"
	"time"
)

// A battle ("Bellashuv"): two learners answer the same questions at the same
// time. More right answers win; with as many, the quicker.
const (
	BattleRandom = "random" // whoever is looking for a rival now
	BattleFriend = "friend" // a friend called with a link, or a rematch
	BattleReplay = "replay" // against a game somebody played earlier
	BattleSolo   = "solo"   // alone; the game waits for later rivals

	BattleWaiting   = "waiting"
	BattlePlaying   = "playing"
	BattleFinished  = "finished"
	BattleCancelled = "cancelled"

	BattleWin   = "win"
	BattleLose  = "lose"
	BattleDraw  = "draw"
	BattleAlone = "solo"
)

// BattlePrefix begins a battle's public id. The same id is the payload of the
// bot's /start link and the app's entry point.
const BattlePrefix = "duel_"

const (
	BattleQuestions = 10
	// BattleAnswerTime is how long one question may take, BattleReveal how long
	// the right answer stays before the next one.
	BattleAnswerTime = 30 * time.Second
	BattleReveal     = 1300 * time.Millisecond
	// BattleCountdown runs from both being there to the first question.
	BattleCountdown = 4 * time.Second
	// battleGrace is for the network: an answer sent at the last moment counts.
	battleGrace = 3 * time.Second
	// BattleHere: somebody whose app asked this lately is looking at the
	// battle. BattleGone: somebody who has not asked for this long is gone.
	BattleHere = 8 * time.Second
	BattleGone = 30 * time.Second
	// BattleInviteLife is how long a friend can answer a call.
	BattleInviteLife = 24 * time.Hour

	BattlePointsWin  = 3
	BattlePointsDraw = 1
	// BattlesPerRival is how many battles a day with the same rival bring
	// points, so that two friends do not fill the rating by themselves.
	BattlesPerRival = 5
)

// Marks of a player, one for each question.
const (
	MarkRight   = '1'
	MarkWrong   = '0'
	MarkTimeout = '-'
)

type BattlePlayer struct {
	ID     int64
	UserID int64
	// Name is the first name; empty for a guest.
	Name     string
	ReplayOf *int64
	// Replay: the answers of a game played before, on PlayedAt.
	Replay     bool
	PlayedAt   *time.Time
	Marks      string
	Choices    []string
	Times      []int
	SeenAt     *time.Time
	CalledAt   *time.Time
	FinishedAt *time.Time
	// Left: gave the battle up.
	Left    bool
	Outcome string
	Points  int
}

func (p *BattlePlayer) Right() int { return strings.Count(p.Marks, string(MarkRight)) }

// Spent is the time all answers took.
func (p *BattlePlayer) Spent() time.Duration {
	var ms int
	for _, t := range p.Times {
		ms += t
	}
	return time.Duration(ms) * time.Millisecond
}

// Here says whether the player's app is showing the battle now.
func (p *BattlePlayer) Here(now time.Time) bool {
	return p.Replay || (p.SeenAt != nil && now.Sub(*p.SeenAt) <= BattleHere)
}

// AnsweredBy is how many questions the player has answered by now. A replayed
// game goes on at the pace it was played.
func (p *BattlePlayer) AnsweredBy(started *time.Time, now time.Time) int {
	if !p.Replay {
		return len(p.Marks)
	}
	if started == nil {
		return 0
	}
	at := *started
	for i, ms := range p.Times {
		at = at.Add(time.Duration(ms) * time.Millisecond)
		if at.After(now) {
			return i
		}
		at = at.Add(BattleReveal)
	}
	return len(p.Times)
}

type Battle struct {
	ID          int64
	PublicID    string
	Kind        string
	Status      string
	PackID      string
	QuestionIDs []string
	RematchOf   *int64
	// Rematch is the public id of the battle asked for after this one.
	Rematch    string
	CreatedAt  time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
	Players    []*BattlePlayer
}

// Of gives the learner's own side and the rival's; either may be nil.
func (b *Battle) Of(userID int64) (me, rival *BattlePlayer) {
	for _, p := range b.Players {
		if p.UserID == userID && !p.Replay && me == nil {
			me = p
		} else {
			rival = p
		}
	}
	return me, rival
}

// Opened is when the player's current question was opened, going by how long
// the earlier ones took.
func (p *BattlePlayer) Opened(started time.Time) time.Time {
	return started.Add(p.Spent() + time.Duration(len(p.Marks))*BattleReveal)
}

// Mark puts down the answer to the current question.
func (p *BattlePlayer) Mark(mark byte, choice string, took time.Duration, total int, now time.Time) {
	p.Marks += string(mark)
	p.Choices = append(p.Choices, choice)
	p.Times = append(p.Times, int(min(max(took, 0), BattleAnswerTime)/time.Millisecond))
	if len(p.Marks) >= total {
		p.FinishedAt = &now
	}
}

// Advance moves the battle on to where it must be by now, and says whether
// anything changed: it begins once both are there, and ends once both are done
// or gone.
func (b *Battle) Advance(now time.Time) bool {
	switch b.Status {
	case BattleWaiting:
		if len(b.Players) == 2 && b.Players[0].Here(now) && b.Players[1].Here(now) {
			b.Start(now)
			return true
		}
		if now.Sub(b.CreatedAt) > BattleInviteLife || (b.Kind == BattleRandom && !b.Players[0].Here(now)) {
			b.Status = BattleCancelled
			return true
		}
	case BattlePlaying:
		changed, over := b.runOut(now), true
		for i, p := range b.Players {
			// Nobody is made to wait for a rival who is gone: what they have not
			// answered is not answered.
			if p.FinishedAt == nil && len(b.Players) == 2 {
				other := b.Players[1-i]
				if other.FinishedAt != nil && !other.Replay && p.SeenAt != nil && now.Sub(*p.SeenAt) > BattleGone {
					for p.FinishedAt == nil {
						p.Mark(MarkTimeout, "", BattleAnswerTime, len(b.QuestionIDs), now)
					}
					changed = true
				}
			}
			over = over && (p.Replay || p.FinishedAt != nil)
		}
		if over {
			b.finish(now)
			return true
		}
		return changed
	}
	return false
}

// runOut puts down the questions whose time is up as not answered.
func (b *Battle) runOut(now time.Time) bool {
	changed := false
	for _, p := range b.Players {
		for p.FinishedAt == nil && !p.Replay && now.Sub(p.Opened(*b.StartedAt)) > BattleAnswerTime+battleGrace {
			p.Mark(MarkTimeout, "", BattleAnswerTime, len(b.QuestionIDs), now)
			changed = true
		}
	}
	return changed
}

func (b *Battle) Start(now time.Time) {
	at := now.Add(BattleCountdown)
	b.Status, b.StartedAt = BattlePlaying, &at
	for _, p := range b.Players {
		if !p.Replay {
			p.SeenAt = &now
		}
	}
}

func (b *Battle) finish(now time.Time) {
	b.Status, b.FinishedAt = BattleFinished, &now
	if len(b.Players) == 1 {
		b.Players[0].Outcome = BattleAlone
		return
	}
	x, y := b.Players[0], b.Players[1]
	lead := x.Right() - y.Right()
	switch {
	case x.Left != y.Left:
		// Who gave up has lost, whatever was answered before.
		lead = 1
		if x.Left {
			lead = -1
		}
	case lead == 0 && x.Right() > 0:
		lead = int((y.Spent() - x.Spent()) / time.Millisecond)
	}
	set := func(p *BattlePlayer, lead int) {
		points := 0
		switch {
		case lead > 0:
			p.Outcome, points = BattleWin, BattlePointsWin
		case lead < 0:
			p.Outcome = BattleLose
		default:
			p.Outcome, points = BattleDraw, BattlePointsDraw
		}
		// Nothing right, nothing earned.
		if !p.Replay && !p.Left && p.Right() > 0 {
			p.Points = points
		}
	}
	set(x, lead)
	set(y, -lead)
}

// Levels by all points earned, lowest first.
var battleLevels = []struct {
	Name string
	From int
}{{"bronze", 0}, {"silver", 50}, {"gold", 150}, {"platinum", 400}}

func BattleLevel(points int) string {
	level := battleLevels[0].Name
	for _, l := range battleLevels {
		if points >= l.From {
			level = l.Name
		}
	}
	return level
}

// BattleStats is what a learner has gathered in battles.
type BattleStats struct {
	Points  int `json:"points"`
	Wins    int `json:"wins"`
	Battles int `json:"battles"`
}

type BattleRank struct {
	Place int    `json:"place"`
	Name  string `json:"name"`
	// Points of the period, Total of all time.
	Points int    `json:"points"`
	Total  int    `json:"-"`
	Level  string `json:"level"`
	Me     bool   `json:"me,omitempty"`
	UserID int64  `json:"-"`
}

type BattleRepository interface {
	// Create saves a new battle with its players. False: that rematch exists.
	Create(ctx context.Context, b *Battle) (bool, error)
	// Get gives a battle, or nil.
	Get(ctx context.Context, publicID string) (*Battle, error)
	// Change gives the battle to fn with nobody else changing it, and saves
	// what fn did if it returns true.
	Change(ctx context.Context, publicID string, fn func(b *Battle) (bool, error)) (*Battle, error)
	Seen(ctx context.Context, playerID int64, now time.Time) error
	// JoinRandom takes the free place of a random battle whose player is there,
	// or returns "".
	JoinRandom(ctx context.Context, userID int64, packID string, now time.Time) (string, error)
	// Current is the battle the learner is playing now, or "".
	Current(ctx context.Context, userID int64) (string, error)
	// DropWaiting cancels the learner's own unanswered searches.
	DropWaiting(ctx context.Context, userID int64) error
	// Questions draws questions that are there in every language.
	Questions(ctx context.Context, packID string, count int) ([]string, error)
	// Replay finds a finished game on questions the learner has not had: that
	// player's, or any if playerID is 0. Nil if there is none.
	Replay(ctx context.Context, userID int64, packID string, playerID int64) (*Battle, *BattlePlayer, error)
	// Stale are the battles left open: their time is up or a player is gone.
	Stale(ctx context.Context, now time.Time) ([]string, error)
	// Credit marks a player's answers as counted; false if they were already.
	Credit(ctx context.Context, playerID int64) (bool, error)
	// ScoredWith is how many battles since then gave the learner points
	// against that rival.
	ScoredWith(ctx context.Context, userID, rivalID int64, since time.Time) (int, error)
	Stats(ctx context.Context, userID int64) (BattleStats, error)
	// Ranking is the first of the period, and the learner's own place if any.
	Ranking(ctx context.Context, userID int64, since time.Time, limit int) ([]BattleRank, *BattleRank, error)
	History(ctx context.Context, userID int64, limit int) ([]*Battle, error)
	// Chat is where the bot can write to the learner; 0 if nowhere.
	Chat(ctx context.Context, userID int64) (chatID int64, locale, telegramLang string, err error)
}
