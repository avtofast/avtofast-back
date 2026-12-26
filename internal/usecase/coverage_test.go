package usecase_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type coverageRecords struct {
	trapAnswers
	records []domain.QuestionRecord
	saved   map[int64]time.Time
}

func (r *coverageRecords) QuestionRecords(context.Context, int64, string) ([]domain.QuestionRecord, error) {
	return append([]domain.QuestionRecord(nil), r.records...), r.err
}

type coverageEnv struct {
	repo     *coverageRecords
	add      func(name, category string, seenDaysAgo int, answers ...bool)
	learning *usecase.LearningUsecase
	practice *usecase.PracticeUsecase
}

func newCoverageEnv(t *testing.T) *coverageEnv {
	mem, cfg := setupTestEnvironment(t)
	e := &coverageEnv{repo: &coverageRecords{}}
	e.learning = usecase.NewLearningUsecase(e.repo, mem, mem, mem, mem, cfg)
	e.practice = usecase.NewPracticeUsecase(mem, mem, mem, mem, mem)
	e.practice.SetPlanner(e.learning)
	// Answers are given latest first.
	e.add = func(name, category string, seenDaysAgo int, answers ...bool) {
		q := &domain.Question{
			PublicID: name, PackID: trapPack, Category: category,
			CorrectChoiceID: "a", Status: "published", Source: &domain.QuestionSource{},
			Translations: map[string]domain.QuestionTranslationData{domain.LocaleUzLatn: {Prompt: name}},
		}
		require.NoError(t, mem.CreateQuestion(context.Background(), q))
		r := domain.QuestionRecord{QuestionID: q.ID, PublicID: name, Category: category, Answers: len(answers)}
		if len(answers) > 0 {
			r.Last, r.LastAt = answers[0], time.Now().AddDate(0, 0, -seenDaysAgo)
		}
		if len(answers) > 1 {
			r.Previous = answers[1]
		}
		e.repo.records = append(e.repo.records, r)
	}
	return e
}

func (e *coverageEnv) start(mode, category string, size int) ([]string, error) {
	req := usecase.CreatePracticeSessionRequest{Mode: mode, PackID: trapPack, QuestionCount: size}
	if category != "" {
		req.Category = &category
	}
	s, err := e.practice.CreateSession(context.Background(), 1, req)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, q := range s.Questions {
		ids = append(ids, q.ID)
	}
	return ids, nil
}

func TestCoverageCountsEveryQuestionOnce(t *testing.T) {
	e := newCoverageEnv(t)
	e.add("strong", "speed", 1, true, true, false)
	e.add("recovered", "speed", 1, true, false)
	e.add("once", "speed", 1, true)
	e.add("slipped", "signs_warning", 1, false, true, true)
	e.add("new", "signs_warning", 0)
	e.add("elsewhere", "not_in_syllabus", 0)

	c, err := e.learning.Coverage(context.Background(), 1, trapPack)
	require.NoError(t, err)
	assert.Equal(t, domain.CoverageCounts{Total: 6, Strong: 1, Once: 2, Wrong: 1, New: 2}, c.CoverageCounts)
	assert.Equal(t, []domain.TopicCoverage{
		{Category: "signs_warning", CoverageCounts: domain.CoverageCounts{Total: 2, Wrong: 1, New: 1}},
		{Category: "speed", CoverageCounts: domain.CoverageCounts{Total: 3, Strong: 1, Once: 2}},
		{Category: "not_in_syllabus", CoverageCounts: domain.CoverageCounts{Total: 1, New: 1}},
	}, c.Topics)
}

func TestStateSessionsServeOnlyTheirState(t *testing.T) {
	e := newCoverageEnv(t)
	e.add("strong", "speed", 9, true, true)
	e.add("once", "speed", 9, true)
	e.add("wrong-recent", "speed", 1, false)
	e.add("wrong-old", "signs_warning", 5, false)
	e.add("wrong-middle", "speed", 3, false, true)
	e.add("new-1", "speed", 0)
	e.add("new-2", "signs_warning", 0)

	// Longest unseen first, and no more than asked for.
	ids, err := e.start(domain.PracticeModeWrong, "", 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"wrong-old", "wrong-middle"}, ids)

	ids, err = e.start(domain.PracticeModeWrong, "speed", 20)
	require.NoError(t, err)
	assert.Equal(t, []string{"wrong-middle", "wrong-recent"}, ids)

	ids, err = e.start(domain.PracticeModeNew, "", 20)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"new-1", "new-2"}, ids)

	ids, err = e.start(domain.PracticeModeOnce, "", 20)
	require.NoError(t, err)
	assert.Equal(t, []string{"once"}, ids)

	// Never topped up with something else.
	_, err = e.start(domain.PracticeModeOnce, "signs_warning", 20)
	assert.ErrorIs(t, err, usecase.ErrNoQuestionsInState)
}

func TestCoverageReportsFailures(t *testing.T) {
	e := newCoverageEnv(t)
	e.repo.err = errors.New("db down")
	_, err := e.learning.Coverage(context.Background(), 1, trapPack)
	assert.Error(t, err)

	mem, cfg := setupTestEnvironment(t)
	_, err = usecase.NewLearningUsecase(nil, mem, mem, mem, mem, cfg).Coverage(context.Background(), 1, trapPack)
	assert.ErrorIs(t, err, usecase.ErrLearningUnavailable)
}
