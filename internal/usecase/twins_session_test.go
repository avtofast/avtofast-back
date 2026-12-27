package usecase_test

import (
	"context"
	"testing"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTwinsComeInPairsWrongOnesFirst(t *testing.T) {
	e := newCoverageEnv(t)
	start := func(locale string, size int) (*usecase.PracticeSessionResponse, error) {
		return e.practice.CreateSession(context.Background(), 1, usecase.CreatePracticeSessionRequest{
			Mode: domain.PracticeModeTwins, PackID: trapPack, Locale: locale, QuestionCount: size,
		})
	}
	_, err := start("", 20)
	assert.ErrorIs(t, err, usecase.ErrNoQuestionsInState)

	pairs := usecase.TwinPairsForTest(domain.LocaleUzLatn)
	add := func(pair int, daysAgo int, first, second []bool) {
		e.add(pairs[pair].Questions[1], "speed", daysAgo, second...)
		e.add(pairs[pair].Questions[0], "speed", daysAgo, first...)
	}
	add(0, 2, []bool{true, true}, []bool{true}) // right, seen lately
	add(1, 9, []bool{true}, []bool{true})       // right, long ago
	add(2, 1, []bool{true}, nil)                // one of the two never seen
	add(3, 1, []bool{true}, []bool{false, true})
	e.add(pairs[4].Questions[0], "speed", 0) // its twin is not in the bank

	s, err := start("", 20)
	require.NoError(t, err)
	var ids []string
	for _, q := range s.Questions {
		ids = append(ids, q.ID)
	}
	var want []string
	for _, i := range []int{3, 2, 1, 0} {
		want = append(want, pairs[i].Questions[:]...)
	}
	assert.Equal(t, want, ids)
	require.Len(t, s.Twins, 4)
	assert.Equal(t, pairs[3], s.Twins[0])

	s, err = start("", 5)
	require.NoError(t, err)
	assert.Len(t, s.Questions, 4)
	assert.Len(t, s.Twins, 2)

	// These questions have no Russian text: no pair is whole in Russian.
	_, err = start(domain.LocaleRu, 20)
	assert.ErrorIs(t, err, usecase.ErrNoQuestionsInState)
}
