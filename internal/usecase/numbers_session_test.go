package usecase_test

import (
	"context"
	"testing"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNumbersArePractisedByGroup(t *testing.T) {
	e := newCoverageEnv(t)
	ctx := context.Background()
	start := func(group, locale string, size int) ([]string, error) {
		s, err := e.practice.CreateSession(ctx, 1, usecase.CreatePracticeSessionRequest{
			Mode: domain.PracticeModeNumbers, PackID: trapPack, NumberGroup: group, Locale: locale, QuestionCount: size,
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
	_, err := start("speed", "", 20)
	assert.ErrorIs(t, err, usecase.ErrNoQuestionsInState)

	speed, age := usecase.NumberQuestionsForTest("speed"), usecase.NumberQuestionsForTest("age")
	e.add(speed[0], "speed", 1, true)
	e.add(speed[1], "speed", 9, true, true)
	e.add(speed[2], "speed", 0)
	e.add(speed[3], "speed", 2, false, true)
	e.add(age[0], "bicycles", 5, false)
	e.add("no-number", "speed", 0)

	ids, err := start("speed", "", 20)
	require.NoError(t, err)
	assert.Equal(t, []string{speed[3], speed[2], speed[1], speed[0]}, ids, "wrong, new, longest unseen")
	ids, err = start("speed", "", 2)
	require.NoError(t, err)
	assert.Equal(t, []string{speed[3], speed[2]}, ids)
	ids, err = start("", "", 20)
	require.NoError(t, err)
	assert.Len(t, ids, 5, "every group")

	_, err = start("nothing", "", 20)
	assert.ErrorIs(t, err, usecase.ErrNoQuestionsInState)
	// These questions have no Russian text.
	_, err = start("speed", domain.LocaleRu, 20)
	assert.ErrorIs(t, err, usecase.ErrNoQuestionsInState)

	groups, err := e.learning.Numbers(ctx, trapPack, domain.LocaleUzLatn)
	require.NoError(t, err)
	counts := map[string]int{}
	for _, g := range groups {
		counts[g.ID] = g.QuestionCount
	}
	assert.Equal(t, 4, counts["speed"])
	assert.Equal(t, 1, counts["age"])
	groups, err = e.learning.Numbers(ctx, trapPack, domain.LocaleRu)
	require.NoError(t, err)
	assert.Zero(t, groups[0].QuestionCount)
}
