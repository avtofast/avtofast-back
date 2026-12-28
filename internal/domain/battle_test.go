package domain

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func playing(start time.Time, players ...*BattlePlayer) *Battle {
	b := &Battle{Kind: BattleRandom, Status: BattleWaiting, QuestionIDs: make([]string, 3), Players: players}
	for i, p := range players {
		if p.UserID == 0 {
			p.UserID = int64(i + 1)
		}
	}
	b.Start(start.Add(-BattleCountdown))
	return b
}

// answer puts down one answer for each mark, each after took.
func answer(b *Battle, p *BattlePlayer, marks string, took time.Duration) time.Time {
	var now time.Time
	for i := range marks {
		now = p.Opened(*b.StartedAt).Add(took)
		p.SeenAt = &now
		p.Mark(marks[i], "a", took, len(b.QuestionIDs), now)
	}
	return now
}

func TestBattleBeginsWhenBothAreThere(t *testing.T) {
	now := time.Now()
	long, just := now.Add(-time.Minute), now.Add(-time.Second)
	b := &Battle{Kind: BattleFriend, Status: BattleWaiting, CreatedAt: long, Players: []*BattlePlayer{{UserID: 1, SeenAt: &long}, {UserID: 2, SeenAt: &just}}}
	assert.False(t, b.Advance(now))
	b.Players[0].SeenAt = &just
	assert.True(t, b.Advance(now))
	assert.Equal(t, BattlePlaying, b.Status)
	assert.Equal(t, now.Add(BattleCountdown), *b.StartedAt)

	// A search is over as soon as nobody is searching; a call waits a day.
	b = &Battle{Kind: BattleRandom, Status: BattleWaiting, CreatedAt: long, Players: []*BattlePlayer{{UserID: 1, SeenAt: &long}}}
	assert.True(t, b.Advance(now))
	assert.Equal(t, BattleCancelled, b.Status)
	b = &Battle{Kind: BattleFriend, Status: BattleWaiting, CreatedAt: long, Players: []*BattlePlayer{{UserID: 1, SeenAt: &long}}}
	assert.False(t, b.Advance(now))
	assert.True(t, b.Advance(now.Add(BattleInviteLife)))
	assert.Equal(t, BattleCancelled, b.Status)
}

func TestWhoWins(t *testing.T) {
	cases := []struct {
		name         string
		x, y         string
		xTook, yTook time.Duration
		want         string
		px, py       int
	}{
		{"more right", "110", "100", 20 * time.Second, time.Second, BattleWin, 3, 0},
		{"as many, quicker", "110", "011", 4 * time.Second, 5 * time.Second, BattleWin, 3, 0},
		{"as many, slower", "110", "011", 5 * time.Second, 4 * time.Second, BattleLose, 0, 3},
		{"all the same", "110", "011", 5 * time.Second, 5 * time.Second, BattleDraw, 1, 1},
		{"nothing right", "000", "000", time.Second, 5 * time.Second, BattleDraw, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x, y := &BattlePlayer{}, &BattlePlayer{}
			b := playing(time.Now(), x, y)
			end := answer(b, x, c.x, c.xTook)
			if last := answer(b, y, c.y, c.yTook); last.After(end) {
				end = last
			}
			assert.True(t, b.Advance(end))
			assert.Equal(t, BattleFinished, b.Status)
			assert.Equal(t, c.want, x.Outcome)
			assert.Equal(t, []int{c.px, c.py}, []int{x.Points, y.Points})
			assert.False(t, b.Advance(end.Add(time.Hour)))
		})
	}
}

func TestWhoIsGoneIsNotWaitedFor(t *testing.T) {
	x, y := &BattlePlayer{}, &BattlePlayer{}
	b := playing(time.Now(), x, y)
	gone := answer(b, y, "1", time.Second)
	end := answer(b, x, "110", time.Second)
	assert.False(t, b.Advance(end))
	assert.True(t, b.Advance(gone.Add(BattleGone+time.Second)))
	assert.Equal(t, BattleFinished, b.Status)
	assert.Equal(t, "1--", y.Marks)
	assert.Equal(t, []string{BattleWin, BattleLose}, []string{x.Outcome, y.Outcome})
}

func TestWhoGivesUpHasLost(t *testing.T) {
	x, y := &BattlePlayer{}, &BattlePlayer{}
	b := playing(time.Now(), x, y)
	gone := answer(b, y, "11", time.Second)
	y.Left, y.FinishedAt = true, &gone
	assert.True(t, b.Advance(answer(b, x, "100", 2*time.Second)))
	assert.Equal(t, []string{BattleWin, BattleLose}, []string{x.Outcome, y.Outcome})
	assert.Equal(t, 0, y.Points)
}

func TestTimeRunsOutByItself(t *testing.T) {
	x := &BattlePlayer{}
	b := playing(time.Now(), x)
	answer(b, x, "1", time.Second)
	opened := x.Opened(*b.StartedAt)
	assert.False(t, b.Advance(opened.Add(BattleAnswerTime+2*time.Second)))
	assert.True(t, b.Advance(opened.Add(BattleAnswerTime+4*time.Second)))
	assert.Equal(t, "1-", x.Marks)
	assert.True(t, b.Advance(opened.Add(time.Hour)))
	assert.Equal(t, "1--", x.Marks)
	assert.Equal(t, BattleFinished, b.Status)
	assert.Equal(t, BattleAlone, x.Outcome)
	assert.False(t, x.Left)
}

func TestReplayGoesAtItsOwnPace(t *testing.T) {
	x, y := &BattlePlayer{}, &BattlePlayer{Replay: true, Marks: "110", Times: []int{2000, 4000, 1000}}
	start := time.Now()
	b := playing(start, x, y)
	for _, c := range []struct {
		at   time.Duration
		want int
	}{{0, 0}, {1900 * time.Millisecond, 0}, {2 * time.Second, 1}, {7200 * time.Millisecond, 1}, {7300 * time.Millisecond, 2}, {time.Minute, 3}} {
		assert.Equal(t, c.want, y.AnsweredBy(b.StartedAt, start.Add(c.at)), c.at)
	}
	end := answer(b, x, "111", time.Second)
	assert.True(t, b.Advance(end))
	assert.Equal(t, BattleWin, x.Outcome)
	assert.Equal(t, 0, y.Points)
}

func TestBattleLevel(t *testing.T) {
	for points, want := range map[int]string{0: "bronze", 49: "bronze", 50: "silver", 150: "gold", 400: "platinum", 9000: "platinum"} {
		assert.Equal(t, want, BattleLevel(points))
	}
}
