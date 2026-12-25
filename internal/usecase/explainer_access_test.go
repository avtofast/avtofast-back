package usecase_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/memory"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExplainerAllowance(t *testing.T) {
	for _, c := range []struct {
		name    string
		premium bool
		use     domain.ExplainerUse
		want    domain.ExplainerAccess
	}{
		{"just joined", false, domain.ExplainerUse{}, domain.ExplainerAccess{State: domain.ExplainerFree, FreeLeft: 10}},
		{"nine in one day", false, domain.ExplainerUse{Total: 9, Today: 9}, domain.ExplainerAccess{State: domain.ExplainerFree, FreeLeft: 1}},
		{"the tenth was today", false, domain.ExplainerUse{Total: 10, Today: 1}, domain.ExplainerAccess{State: domain.ExplainerLocked, Daily: true}},
		{"a new day after ten", false, domain.ExplainerUse{Total: 10}, domain.ExplainerAccess{State: domain.ExplainerFree, FreeLeft: 1, Daily: true}},
		{"today's one is used", false, domain.ExplainerUse{Total: 25, Today: 1}, domain.ExplainerAccess{State: domain.ExplainerLocked, Daily: true}},
		{"premium", true, domain.ExplainerUse{Total: 25, Today: 1}, domain.ExplainerAccess{State: domain.ExplainerPremium}},
	} {
		assert.Equal(t, c.want, domain.NewExplainerAccess(c.premium, c.use), c.name)
	}
}

func TestDayStartsInTashkent(t *testing.T) {
	// 18:59 and 19:00 UTC are either side of midnight there.
	before := time.Date(2027, 1, 5, 18, 59, 0, 0, time.UTC)
	assert.True(t, domain.StartOfDay(before).Equal(time.Date(2027, 1, 4, 19, 0, 0, 0, time.UTC)))
	assert.True(t, domain.StartOfDay(before.Add(time.Minute)).Equal(time.Date(2027, 1, 5, 19, 0, 0, 0, time.UTC)))
}

type explainerStub map[string]string

func (a explainerStub) AudioURL(id, locale string) string { return a[id+"|"+locale] }
func (a explainerStub) VideoURL(id, locale string) string { return a["film "+id+"|"+locale] }

func TestExplainersOpenOneQuestionAtATime(t *testing.T) {
	ctx := context.Background()
	mem, _ := setupTestEnvironment(t)
	user, err := mem.GetOrCreateByProvider(ctx, "telegram", "2", "", "", "Learner")
	require.NoError(t, err)

	stub := explainerStub{"q-001|" + domain.LocaleUzLatn: "/medias/x.m4a", "film q-001|" + domain.LocaleUzLatn: "/medias/x.mp4"}
	for i := range 20 {
		stub[fmt.Sprintf("extra-%d|%s", i, domain.LocaleUzLatn)] = "/medias/e.m4a"
	}
	uc := usecase.NewPracticeUsecase(mem, mem, mem, mem, mem)
	uc.SetExplainers(stub, usecase.NewBillingUsecase(mem, mem, mem))
	questions := func(locale string) map[string]domain.ClientQuestionPayload {
		s, err := uc.CreateSession(ctx, user.ID, usecase.CreatePracticeSessionRequest{
			Mode: domain.PracticeModeAdaptive, PackID: "uz-theory-2026-09", Locale: locale, QuestionCount: 2,
		})
		require.NoError(t, err)
		require.Len(t, s.Questions, 2)
		return map[string]domain.ClientQuestionPayload{s.Questions[0].ID: s.Questions[0], s.Questions[1].ID: s.Questions[1]}
	}
	open := func(id string) (*usecase.OpenedExplainer, error) {
		return uc.OpenExplainer(ctx, user.ID, id, domain.LocaleUzLatn)
	}

	// Not opened: the question says what it has, and gives no address away.
	q := questions(domain.LocaleUzLatn)
	assert.True(t, q["q-001"].AudioLocked)
	assert.True(t, q["q-001"].ExplainerVideoLocked)
	assert.Empty(t, q["q-001"].AudioURL)
	assert.Empty(t, q["q-001"].ExplainerVideoURL)
	assert.False(t, q["q-002"].AudioLocked)
	assert.False(t, q["q-002"].ExplainerVideoLocked)

	// Audio and video of one question are one opening, however often played.
	for range 3 {
		res, err := open("q-001")
		require.NoError(t, err)
		assert.Equal(t, "/medias/x.m4a", res.AudioURL)
		assert.Equal(t, "/medias/x.mp4", res.VideoURL)
		assert.Equal(t, 9, res.Access.FreeLeft)
	}
	q = questions(domain.LocaleUzLatn)
	assert.Equal(t, "/medias/x.m4a", q["q-001"].AudioURL)
	assert.Equal(t, "/medias/x.mp4", q["q-001"].ExplainerVideoURL)
	assert.False(t, q["q-001"].AudioLocked)
	assert.Empty(t, questions(domain.LocaleRu)["q-001"].AudioURL, "not recorded in Russian")

	// A question with nothing to open costs nothing.
	_, err = open("q-002")
	require.ErrorIs(t, err, usecase.ErrNoExplainer)

	// Many at once: exactly the nine that are left get through.
	var wg sync.WaitGroup
	var opened, refused atomic.Int32
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch _, err := open(fmt.Sprintf("extra-%d", i)); {
			case err == nil:
				opened.Add(1)
			case errors.Is(err, usecase.ErrExplainerLocked):
				refused.Add(1)
			}
		}()
	}
	wg.Wait()
	assert.EqualValues(t, 9, opened.Load())
	assert.EqualValues(t, 11, refused.Load())
	_, err = open("q-001")
	require.NoError(t, err, "what was opened stays open")

	// The next day has one more.
	for id := range mem.ExplainerOpens[user.ID] {
		mem.ExplainerOpens[user.ID][id] = time.Now().AddDate(0, 0, -1)
	}
	left := 0
	for i := range 20 {
		if _, ok := mem.ExplainerOpens[user.ID][fmt.Sprintf("extra-%d", i)]; ok {
			continue
		}
		if _, err := open(fmt.Sprintf("extra-%d", i)); err == nil {
			left++
		}
	}
	assert.Equal(t, 1, left)

	require.NoError(t, mem.SaveEntitlement(ctx, &domain.Entitlement{UserID: user.ID, Tier: domain.TierPremium, Status: "active"}))
	used := len(mem.ExplainerOpens[user.ID])
	for i := range 20 {
		_, err := open(fmt.Sprintf("extra-%d", i))
		require.NoError(t, err)
	}
	assert.Len(t, mem.ExplainerOpens[user.ID], used, "Premium does not use up the free ones")
}

func TestDailyGoalSetsLessonLength(t *testing.T) {
	ctx := context.Background()
	mem, _ := setupTestEnvironment(t)
	user, err := mem.GetOrCreateByProvider(ctx, "telegram", "3", "", "", "Learner")
	require.NoError(t, err)

	profile, planner := usecase.NewProfileUsecase(mem, mem), &sizePlanner{mem: mem}
	uc := usecase.NewPracticeUsecase(mem, mem, mem, mem, mem)
	uc.SetPlanner(planner)
	_, err = uc.CreateSession(ctx, user.ID, usecase.CreatePracticeSessionRequest{Mode: domain.PracticeModeLesson, PackID: "uz-theory-2026-09"})
	require.NoError(t, err)
	assert.Zero(t, planner.size, "the planner decides from the goal")

	goal := func() int {
		d, err := usecase.NewDashboardUsecase(mem, mem, mem, mem).GetDashboard(ctx, user.ID)
		require.NoError(t, err)
		return d.DailyGoal.Target
	}
	assert.Equal(t, domain.DefaultDailyGoal, goal())
	require.NoError(t, profile.SaveOnboarding(ctx, user.ID, &domain.UserOnboarding{AcquisitionSource: "instagram", TargetExamDate: "2027-03-01", DailyQuestionGoal: 20}))
	ob, err := profile.SetDailyGoal(ctx, user.ID, 80)
	require.NoError(t, err)
	assert.Equal(t, "2027-03-01", ob.TargetExamDate, "the exam date is not touched")
	assert.Equal(t, 80, goal())

	assert.Equal(t, []int{15, 30, 60}, []int{domain.StudyMinutes(20), domain.StudyMinutes(40), domain.StudyMinutes(80)})
}

// sizePlanner records how long a lesson it was asked for.
type sizePlanner struct {
	usecase.QuestionPlanner
	mem  *memory.MemoryStore
	size int
}

func (p *sizePlanner) LessonQuestions(ctx context.Context, _ int64, packID string, size int) ([]*domain.Question, *domain.LessonStatus, error) {
	p.size = size
	qs, err := p.mem.GetRandomQuestions(ctx, packID, 2, "")
	return qs, &domain.LessonStatus{}, err
}
