package usecase_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMistakeReviewIsOnlyTheDueMistakes(t *testing.T) {
	mem, _ := setupTestEnvironment(t)
	practice := usecase.NewPracticeUsecase(mem, mem, mem, mem, mem)
	ctx := context.Background()

	question := map[string]*domain.Question{}
	for i := range 30 {
		name, category := fmt.Sprintf("q%02d", i), "speed"
		if i%2 == 1 {
			category = "signs_warning"
		}
		q := &domain.Question{
			PublicID: name, PackID: trapPack, Category: category,
			CorrectChoiceID: "a", Status: "published", Source: &domain.QuestionSource{},
			Translations: map[string]domain.QuestionTranslationData{domain.LocaleUzLatn: {Prompt: name}},
		}
		require.NoError(t, mem.CreateQuestion(ctx, q))
		question[name] = q
	}
	wrong := func(userID int64, name string, dueIn time.Duration) {
		require.NoError(t, mem.UpsertMistake(ctx, userID, question[name].ID, false))
		mem.UserMistakes[fmt.Sprintf("%d:%d", userID, question[name].ID)].NextReviewAt = time.Now().Add(dueIn)
	}
	start := func(category string, size int) ([]string, error) {
		req := usecase.CreatePracticeSessionRequest{Mode: domain.PracticeModeMistakeReview, PackID: trapPack, QuestionCount: size}
		if category != "" {
			req.Category = &category
		}
		s, err := practice.CreateSession(ctx, 1, req)
		if err != nil {
			return nil, err
		}
		var ids []string
		for _, q := range s.Questions {
			ids = append(ids, q.ID)
		}
		return ids, nil
	}

	// Nothing due: today's mistake comes back tomorrow, another learner's never.
	wrong(1, "q07", 20*time.Hour)
	wrong(2, "q09", -time.Hour)
	_, err := start("", 20)
	assert.ErrorIs(t, err, usecase.ErrNoQuestionsInState)

	// Two due: two questions, the longest waiting first.
	wrong(1, "q04", -time.Hour)
	wrong(1, "q11", -5*time.Hour)
	ids, err := start("", 20)
	require.NoError(t, err)
	assert.Equal(t, []string{"q11", "q04"}, ids)

	ids, err = start("speed", 20)
	require.NoError(t, err)
	assert.Equal(t, []string{"q04"}, ids)
	_, err = start("overtaking", 20)
	assert.ErrorIs(t, err, usecase.ErrNoQuestionsInState)

	// More than a session holds: a session's worth.
	for i := range 30 {
		wrong(1, fmt.Sprintf("q%02d", i), -time.Hour)
	}
	ids, err = start("", 20)
	require.NoError(t, err)
	assert.Len(t, ids, 20)

	// The mixed practice still draws from the whole bank.
	s, err := practice.CreateSession(ctx, 3, usecase.CreatePracticeSessionRequest{Mode: "adaptive", PackID: trapPack, QuestionCount: 20})
	require.NoError(t, err)
	assert.Len(t, s.Questions, 20)
}
