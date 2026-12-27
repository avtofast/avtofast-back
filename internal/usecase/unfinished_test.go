package usecase_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/memory"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type unfinishedEnv struct {
	t        *testing.T
	mem      *memory.MemoryStore
	practice *usecase.PracticeUsecase
}

func newUnfinishedEnv(t *testing.T) *unfinishedEnv {
	mem, cfg := setupTestEnvironment(t)
	e := &unfinishedEnv{t: t, mem: mem, practice: usecase.NewPracticeUsecase(mem, mem, mem, mem, mem)}
	e.practice.SetPlanner(usecase.NewLearningUsecase(&coverageRecords{}, mem, mem, mem, mem, cfg))
	for i := range 45 {
		name := fmt.Sprintf("q%02d", i)
		require.NoError(t, mem.CreateQuestion(context.Background(), &domain.Question{
			PublicID: name, PackID: trapPack, Category: "speed",
			CorrectChoiceID: "a", Status: "published", Source: &domain.QuestionSource{},
			Translations: map[string]domain.QuestionTranslationData{
				domain.LocaleUzLatn: {Prompt: name}, domain.LocaleRu: {Prompt: name + " ru"},
			},
		}))
	}
	return e
}

func (e *unfinishedEnv) start(req usecase.CreatePracticeSessionRequest) *usecase.PracticeSessionResponse {
	req.PackID = trapPack
	s, err := e.practice.CreateSession(context.Background(), 1, req)
	require.NoError(e.t, err)
	return s
}

// answer answers the next n questions, the first one wrong.
func (e *unfinishedEnv) answer(s *usecase.PracticeSessionResponse, from, n int) {
	for i := from; i < from+n; i++ {
		choice := "a"
		if i == 0 {
			choice = "b"
		}
		_, err := e.practice.SubmitAnswer(context.Background(), 1, s.ID, domain.PracticeAnswerSubmission{
			QuestionID: s.Questions[i].ID, SelectedChoiceID: choice, ElapsedMs: 1000 + i,
		})
		require.NoError(e.t, err)
	}
}

func (e *unfinishedEnv) left() *usecase.Unfinished {
	res, err := e.practice.Unfinished(context.Background(), 1, trapPack)
	require.NoError(e.t, err)
	return res
}

func ids(s *usecase.PracticeSessionResponse) (list []string) {
	for _, q := range s.Questions {
		list = append(list, q.ID)
	}
	return
}

func TestTestLeftHalfwayGoesOn(t *testing.T) {
	e := newUnfinishedEnv(t)
	ctx := context.Background()
	speed, one, two := "speed", 1, 2
	first := usecase.CreatePracticeSessionRequest{Mode: "category", Category: &speed, TestIndex: &one, QuestionCount: 20, Resume: true}

	// Opened and not answered: nothing to go on with.
	s := e.start(first)
	assert.Equal(t, &usecase.Unfinished{}, e.left())

	e.answer(s, 0, 7)
	left := e.left()
	require.NotNil(t, left.Test)
	assert.Nil(t, left.Lesson)
	assert.Equal(t, domain.RecentSession{
		ID: s.ID, Mode: "category", Category: &speed, TestIndex: &one, TotalQuestions: 20, AnsweredCount: 7, CorrectCount: 6,
	}, *left.Test)

	// The same questions with the answers given, in the language read now.
	r, err := e.practice.ResumeSession(ctx, 1, s.ID, domain.LocaleRu)
	require.NoError(t, err)
	assert.Equal(t, ids(s), ids(r))
	assert.Equal(t, r.Questions[0].ID+" ru", r.Questions[0].Prompt)
	require.Len(t, r.Answers, 7)
	assert.Equal(t, "b", r.Answers[0].SelectedChoiceID)
	assert.False(t, r.Answers[0].IsCorrect)
	assert.Equal(t, 1006, r.Answers[6].ElapsedMs)

	// Asked for by its number it is the same one; another test is not, and
	// neither is this one for a client that does not ask to go on.
	assert.Equal(t, s.ID, e.start(first).ID)
	other := first
	other.TestIndex = &two
	assert.NotEqual(t, s.ID, e.start(other).ID)
	plain := first
	plain.Resume = false
	assert.NotEqual(t, s.ID, e.start(plain).ID)
	random := e.start(usecase.CreatePracticeSessionRequest{Mode: "adaptive", QuestionCount: 20, Resume: true})
	assert.NotEqual(t, s.ID, random.ID)

	// Not another learner's.
	_, err = e.practice.ResumeSession(ctx, 2, s.ID, "")
	assert.ErrorIs(t, err, usecase.ErrSessionNotFound)

	// The one answered last is offered.
	e.answer(random, 0, 1)
	assert.Equal(t, random.ID, e.left().Test.ID)
	// The one before it is finished, and its answers are credited.
	assert.Equal(t, domain.ExamStatusCompleted, e.mem.PracticeSessions[s.ID].Status)
	assert.Equal(t, 6*12+2, e.mem.UserStats[1].XP)
	e.answer(random, 1, 1)
	assert.Equal(t, 6*12+2, e.mem.UserStats[1].XP, "once")

	// Finished: gone, whether by the last answer or by the learner.
	done, err := e.practice.CompleteSession(ctx, 1, random.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, done.AnsweredCount)
	assert.Nil(t, e.left().Test)
	_, err = e.practice.ResumeSession(ctx, 1, s.ID, "")
	assert.ErrorIs(t, err, usecase.ErrSessionNotFound)
	assert.NotEqual(t, s.ID, e.start(first).ID)

	s = e.start(first)
	e.answer(s, 0, 20)
	assert.Nil(t, e.left().Test, "nothing left to answer")

	// A week later it is no longer offered.
	s = e.start(first)
	e.answer(s, 0, 3)
	e.mem.PracticeSessions[s.ID].CreatedAt = time.Now().AddDate(0, 0, -8)
	assert.Nil(t, e.left().Test)
}

func TestLessonLeftHalfwayGoesOn(t *testing.T) {
	e := newUnfinishedEnv(t)
	lesson := usecase.CreatePracticeSessionRequest{Mode: domain.PracticeModeLesson, Resume: true}

	s := e.start(lesson)
	assert.Empty(t, s.Answers)
	total := len(s.Questions)
	require.Greater(t, total, 8)
	e.answer(s, 0, 7)

	left := e.left()
	assert.Nil(t, left.Test)
	require.NotNil(t, left.Lesson)
	assert.Equal(t, 7, left.Lesson.AnsweredCount)

	r := e.start(lesson)
	assert.Equal(t, s.ID, r.ID)
	assert.Len(t, r.Answers, 7)
	require.NotNil(t, r.Lesson)
	assert.Equal(t, 7, r.Lesson.Answered)

	e.answer(s, 7, total-7)
	assert.NotEqual(t, s.ID, e.start(lesson).ID, "a whole lesson is followed by the next part")
}

// Leaving a test halfway is still a day of study.
func TestAnAnswerKeepsTheStreak(t *testing.T) {
	ctx := context.Background()
	day := func(ago int) *string {
		d := time.Now().In(domain.LearnerZone).AddDate(0, 0, -ago).Format("2006-01-02")
		return &d
	}
	for _, c := range []struct {
		last         *string
		before, want int
	}{{nil, 0, 1}, {day(1), 4, 5}, {day(0), 4, 4}, {day(3), 4, 1}} {
		e := newUnfinishedEnv(t)
		e.mem.UserStats[1] = &domain.UserStats{UserID: 1, XP: 50, StreakDays: c.before, LastActivityDate: c.last}
		s := e.start(usecase.CreatePracticeSessionRequest{Mode: "adaptive", QuestionCount: 5})
		e.answer(s, 0, 2)
		stats, err := e.mem.GetUserStats(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, c.want, stats.StreakDays)
		assert.Equal(t, 50, stats.XP)
	}
}
