package usecase_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/memory"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const trapPack = "uz-theory-2026-09"

// trapAnswers stands in for the learning repository: only what the trap set
// and the profile around it read.
type trapAnswers struct {
	domain.LearningRepository
	stats []domain.FirstAnswers
	known map[int64]map[int64]bool // learner → questions just answered right
	since time.Time
	err   error
}

func (r *trapAnswers) FirstAnswers(context.Context, string) ([]domain.FirstAnswers, error) {
	return r.stats, r.err
}

func (r *trapAnswers) RecentlyCorrect(_ context.Context, userID int64, since time.Time) (map[int64]bool, error) {
	r.since = since
	return r.known[userID], nil
}

func (r *trapAnswers) TopicAnswers(context.Context, int64, int) ([]domain.TopicAnswers, error) {
	return nil, nil
}

func (r *trapAnswers) LatestDiagnostic(context.Context, int64) (*domain.DiagnosticSummary, error) {
	return nil, nil
}

func (r *trapAnswers) GroupExamWeights(context.Context, string) (map[string]float64, error) {
	return nil, nil
}

type trapEnv struct {
	mem      *memory.MemoryStore
	repo     *trapAnswers
	learning *usecase.LearningUsecase
	practice *usecase.PracticeUsecase
}

func newTrapEnv(t *testing.T) *trapEnv {
	mem, cfg := setupTestEnvironment(t)
	repo := &trapAnswers{known: map[int64]map[int64]bool{}}
	learning := usecase.NewLearningUsecase(repo, mem, mem, mem, mem, cfg)
	practice := usecase.NewPracticeUsecase(mem, mem, mem, mem, mem)
	practice.SetPlanner(learning)
	return &trapEnv{mem: mem, repo: repo, learning: learning, practice: practice}
}

// add puts a question in the bank along with how learners first answered it.
func (e *trapEnv) add(t *testing.T, name string, learners, wrong int) *domain.Question {
	q := &domain.Question{
		PublicID: name, PackID: trapPack, Category: domain.CategoryRoadSigns,
		CorrectChoiceID: "a", Status: "published", Source: &domain.QuestionSource{},
		Translations: map[string]domain.QuestionTranslationData{domain.LocaleUzLatn: {Prompt: name}},
	}
	require.NoError(t, e.mem.CreateQuestion(context.Background(), q))
	e.repo.stats = append(e.repo.stats, domain.FirstAnswers{QuestionID: q.ID, PublicID: name, Learners: learners, Wrong: wrong})
	return q
}

// addEasy adds n judged questions that 1 learner in 100 gets wrong.
func (e *trapEnv) addEasy(t *testing.T, n int) {
	for i := range n {
		e.add(t, fmt.Sprintf("easy-%03d", i), 100, 1)
	}
}

func (e *trapEnv) start(userID int64, size int) ([]string, error) {
	s, err := e.practice.CreateSession(context.Background(), userID, usecase.CreatePracticeSessionRequest{
		Mode: domain.PracticeModeTraps, PackID: trapPack, QuestionCount: size,
	})
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, q := range s.Questions {
		ids = append(ids, q.ID)
	}
	return ids, nil
}

func (e *trapEnv) count(t *testing.T, userID int64) int {
	p, err := e.learning.Profile(context.Background(), userID, trapPack)
	require.NoError(t, err)
	return p.TrapQuestionCount
}

func TestTrapsAreOrderedByShareOfWrongFirstAnswers(t *testing.T) {
	e := newTrapEnv(t)
	e.addEasy(t, 20)
	// By count of wrong answers alone, "popular" would come first.
	e.add(t, "popular", 1000, 300)
	e.add(t, "half-few", 20, 10)
	e.add(t, "hardest", 25, 20)
	e.add(t, "half-many", 60, 30)

	ids, err := e.start(1, 4)
	require.NoError(t, err)
	assert.Equal(t, []string{"hardest", "half-many", "half-few", "popular"}, ids)
}

func TestTrapsNeedEnoughLearnersPerQuestion(t *testing.T) {
	e := newTrapEnv(t)
	e.addEasy(t, 20)
	e.add(t, "nineteen", 19, 19) // everyone wrong, still too few to say
	e.add(t, "twenty", 20, 10)
	e.add(t, "never-wrong", 50, 0)

	ids, err := e.start(1, 50)
	require.NoError(t, err)
	assert.Equal(t, "twenty", ids[0])
	assert.Len(t, ids, 21)
	assert.NotContains(t, ids, "nineteen")
	assert.NotContains(t, ids, "never-wrong")
	assert.Equal(t, 21, e.count(t, 1))
}

func TestTrapsStayHiddenUntilEnoughQuestionsAreJudged(t *testing.T) {
	e := newTrapEnv(t)
	e.addEasy(t, 19)
	e.add(t, "nineteen", 19, 19)

	assert.Zero(t, e.count(t, 1))
	_, err := e.start(1, 20)
	assert.ErrorIs(t, err, usecase.ErrNoTrapQuestions)
	assert.Empty(t, e.mem.PracticeSessions, "no session is left behind, and nothing fills in")
}

func TestTrapsLeaveOutWhatTheLearnerJustGotRight(t *testing.T) {
	e := newTrapEnv(t)
	e.addEasy(t, 20)
	hard := e.add(t, "hard", 40, 30)
	next := e.add(t, "next", 40, 20)
	e.repo.known[1] = map[int64]bool{hard.ID: true}

	ids, err := e.start(1, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{next.PublicID}, ids)
	assert.Equal(t, 21, e.count(t, 1))
	assert.WithinDuration(t, time.Now().AddDate(0, 0, -3), e.repo.since, time.Minute)

	// Another learner still gets it.
	ids, err = e.start(2, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{hard.PublicID}, ids)

	// Everything answered right: nothing to offer, and no old ones instead.
	for _, s := range e.repo.stats {
		e.repo.known[1][s.QuestionID] = true
	}
	assert.Zero(t, e.count(t, 1))
	_, err = e.start(1, 20)
	assert.ErrorIs(t, err, usecase.ErrNoTrapQuestions)
}

func TestTrapSetIsCapped(t *testing.T) {
	e := newTrapEnv(t)
	e.addEasy(t, 250)
	assert.Equal(t, 200, e.count(t, 1))
}

func TestProfileSurvivesATrapFailure(t *testing.T) {
	e := newTrapEnv(t)
	e.repo.err = errors.New("database is away")
	assert.Zero(t, e.count(t, 1))
}
