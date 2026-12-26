package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (r *coverageRecords) SaveQuestion(_ context.Context, _ int64, questionID string) (bool, error) {
	for _, q := range r.records {
		if q.PublicID == questionID {
			if r.saved == nil {
				r.saved = map[int64]time.Time{}
			}
			r.saved[q.QuestionID] = time.Now().Add(time.Duration(len(r.saved)) * time.Minute)
			return true, nil
		}
	}
	return false, nil
}

func (r *coverageRecords) UnsaveQuestion(_ context.Context, _ int64, questionID string) error {
	for _, q := range r.records {
		if q.PublicID == questionID {
			delete(r.saved, q.QuestionID)
		}
	}
	return nil
}

func (r *coverageRecords) SavedQuestions(context.Context, int64) (map[int64]time.Time, error) {
	return r.saved, nil
}

func TestSavedQuestionsListAndPractice(t *testing.T) {
	e := newCoverageEnv(t)
	ctx := context.Background()
	e.add("recent", "speed", 1, true, true)
	e.add("old", "speed", 8, false)
	e.add("never", "signs_warning", 0)
	e.add("not-saved", "speed", 3, true)

	_, err := e.start(domain.PracticeModeSaved, "", 20)
	assert.ErrorIs(t, err, usecase.ErrNoQuestionsInState)

	for _, id := range []string{"recent", "old", "never"} {
		require.NoError(t, e.learning.SaveQuestion(ctx, 1, id, true))
	}
	assert.ErrorIs(t, e.learning.SaveQuestion(ctx, 1, "no-such", true), usecase.ErrQuestionNotFound)

	// The list: latest saved first, with the state of each.
	list, err := e.learning.SavedList(ctx, 1, trapPack, domain.LocaleRu)
	require.NoError(t, err)
	var got [][2]string
	for _, q := range list {
		assert.Equal(t, q.ID, q.Prompt) // no Russian text: Uzbek stands in
		got = append(got, [2]string{q.ID, string(q.State)})
	}
	assert.Equal(t, [][2]string{{"never", "new"}, {"old", "wrong"}, {"recent", "strong"}}, got)

	// Practice: longest unseen first, or from the question asked for.
	ids, err := e.start(domain.PracticeModeSaved, "", 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"never", "old"}, ids)
	qs, err := e.learning.SavedForPractice(ctx, 1, trapPack, "recent", 2)
	require.NoError(t, err)
	assert.Equal(t, "recent", qs[0].PublicID)
	assert.Equal(t, "never", qs[1].PublicID)

	require.NoError(t, e.learning.SaveQuestion(ctx, 1, "old", false))
	require.NoError(t, e.learning.SaveQuestion(ctx, 1, "old", false))
	ids, err = e.start(domain.PracticeModeSaved, "", 20)
	require.NoError(t, err)
	assert.Equal(t, []string{"never", "recent"}, ids)
}
