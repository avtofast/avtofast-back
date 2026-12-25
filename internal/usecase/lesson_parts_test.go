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

func TestLessonNextPart(t *testing.T) {
	for _, c := range []struct{ answered, goal, want int }{
		{0, 20, 20}, {0, 40, 20}, {20, 40, 20}, {60, 80, 20},
		{7, 40, 13}, {27, 80, 13}, // a part left halfway is finished first
		{0, 10, 10}, {40, 50, 10}, // a goal that is not whole parts
		{40, 40, 20}, {55, 40, 20}, // done: an extra one, if they want it
		{20, 80, 20}, {0, 500, 20},
	} {
		assert.Equal(t, c.want, domain.NewLessonStatus(c.answered, c.goal).NextPart(), "%+v", c)
	}
}

func TestLessonComesInParts(t *testing.T) {
	ctx := context.Background()
	e := newTrapEnv(t)
	for i := range 120 {
		e.add(t, fmt.Sprintf("lesson-%d", i), 0, 0)
	}
	user, err := e.mem.GetOrCreateByProvider(ctx, "telegram", "parts", "", "", "Learner")
	require.NoError(t, err)
	profile := usecase.NewProfileUsecase(e.mem, e.mem)
	_, err = profile.SetDailyGoal(ctx, user.ID, 40)
	require.NoError(t, err)

	status := func() domain.LessonStatus {
		d, err := usecase.NewDashboardUsecase(e.mem, e.mem, e.mem, e.mem).GetDashboard(ctx, user.ID)
		require.NoError(t, err)
		return d.Lesson
	}
	start := func(mode string) *usecase.PracticeSessionResponse {
		s, err := e.practice.CreateSession(ctx, user.ID, usecase.CreatePracticeSessionRequest{Mode: mode, PackID: trapPack, Locale: domain.LocaleUzLatn})
		require.NoError(t, err)
		return s
	}
	seen := map[string]bool{}
	answer := func(s *usecase.PracticeSessionResponse, n int, at time.Time) {
		for _, q := range s.Questions[:n] {
			assert.False(t, seen[q.ID], "%s twice in one day's lesson", q.ID)
			seen[q.ID] = true
			_, err := e.practice.SubmitAnswer(ctx, user.ID, s.ID, domain.PracticeAnswerSubmission{QuestionID: q.ID, SelectedChoiceID: "b", AnsweredAt: at})
			require.NoError(t, err)
		}
	}

	// Yesterday's lesson is not today's.
	answer(start(domain.PracticeModeLesson), 5, domain.StartOfDay(time.Now()).Add(-time.Minute))
	clear(seen)
	assert.Equal(t, domain.LessonStatus{Answered: 0, Target: 40, PartSize: 20}, status())

	// Neither is practice outside lessons.
	other := start("adaptive")
	require.NotEmpty(t, other.Questions)
	assert.Nil(t, other.Lesson)
	answer(other, 1, time.Time{})
	clear(seen)
	assert.Zero(t, status().Answered)

	first := start(domain.PracticeModeLesson)
	require.Len(t, first.Questions, 20)
	assert.Equal(t, 0, first.Lesson.Answered)
	answer(first, 7, time.Time{})

	rest := start(domain.PracticeModeLesson)
	require.Len(t, rest.Questions, 13, "the part left halfway is finished")
	assert.Equal(t, 7, rest.Lesson.Answered)
	answer(rest, 13, time.Time{})

	second := start(domain.PracticeModeLesson)
	require.Len(t, second.Questions, 20)
	assert.Equal(t, 20, second.Lesson.Answered)
	answer(second, 20, time.Time{})
	assert.Equal(t, domain.LessonStatus{Answered: 40, Target: 40, PartSize: 20}, status())

	// More time a day makes it a longer lesson, with what was done still done.
	_, err = profile.SetDailyGoal(ctx, user.ID, 80)
	require.NoError(t, err)
	assert.Equal(t, domain.LessonStatus{Answered: 40, Target: 80, PartSize: 20}, status())
}
