package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type liveVerdict struct {
	SelectedChoiceID string `json:"selectedChoiceId"`
	CorrectChoiceID  string `json:"correctChoiceId"`
	IsCorrect        bool   `json:"isCorrect"`
	MistakeCount     int    `json:"mistakeCount"`
	MistakesAllowed  int    `json:"mistakesAllowed"`
	Failed           bool   `json:"failed"`
}

// startLiveExam begins a full twenty-question exam in the live format and
// returns its id, its question ids and the right choice of each.
func startLiveExam(t *testing.T, s *TestSuite) (string, []string, map[string]string) {
	t.Helper()
	ctx := context.Background()
	for i := range 18 {
		require.NoError(t, s.Store.CreateQuestion(ctx, &domain.Question{
			PublicID: fmt.Sprintf("live-%02d", i), PackID: "uz-theory-2026-09", ContentVersion: "2026.09.1",
			Category: domain.CategoryRoadSigns, CorrectChoiceID: "a", Status: "published",
			Translations: map[string]domain.QuestionTranslationData{domain.LocaleUzLatn: {
				Prompt: "Savol?", Choices: []domain.ChoiceItem{{ID: "a", Text: "A"}, {ID: "b", Text: "B"}},
			}},
		}))
	}
	resp := s.doRequest("POST", "/v1/mock-exams", map[string]any{
		"packId": "uz-theory-2026-09", "locale": "uz-Latn-UZ", "format": domain.ExamFormatLive,
	}, s.UserToken)
	require.Equal(t, fiber.StatusCreated, resp.StatusCode)
	var exam struct {
		ID        string `json:"id"`
		Questions []struct {
			ID              string `json:"id"`
			CorrectChoiceID string `json:"correctChoiceId"`
		} `json:"questions"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&exam))
	require.Len(t, exam.Questions, 20)

	ids := make([]string, 0, 20)
	right := map[string]string{}
	for _, q := range exam.Questions {
		assert.Empty(t, q.CorrectChoiceID, "the answer must not arrive with the question")
		ids = append(ids, q.ID)
		right[q.ID] = "a"
		if q.ID == "cross-027" {
			right[q.ID] = "b"
		}
	}
	return exam.ID, ids, right
}

func answerLive(s *TestSuite, examID, questionID, choice string) *http.Response {
	return s.doRequest("PUT", "/v1/mock-exams/"+examID+"/answers/"+questionID, map[string]any{"selectedChoiceId": choice, "elapsedMs": 1000}, s.UserToken)
}

func readVerdict(t *testing.T, resp *http.Response) liveVerdict {
	t.Helper()
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	var v liveVerdict
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&v))
	return v
}

func other(choice string) string {
	if choice == "a" {
		return "b"
	}
	return "a"
}

type liveResult struct {
	CorrectCount int  `json:"correctCount"`
	Passed       bool `json:"passed"`
}

func submitLive(t *testing.T, s *TestSuite, examID string) liveResult {
	t.Helper()
	resp := s.doRequest("POST", "/v1/mock-exams/"+examID+"/submit", nil, s.UserToken)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	var r liveResult
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&r))
	return r
}

func TestE2E_LiveExamThirdMistakeFails(t *testing.T) {
	s := setupE2ETest(t)
	examID, ids, right := startLiveExam(t, s)

	v := readVerdict(t, answerLive(s, examID, ids[0], right[ids[0]]))
	assert.True(t, v.IsCorrect)
	assert.Equal(t, right[ids[0]], v.CorrectChoiceID)
	assert.Equal(t, 2, v.MistakesAllowed)

	for i := 1; i <= 2; i++ {
		v = readVerdict(t, answerLive(s, examID, ids[i], other(right[ids[i]])))
		assert.False(t, v.IsCorrect)
		assert.Equal(t, i, v.MistakeCount)
		assert.False(t, v.Failed, "two mistakes still pass")
	}

	v = readVerdict(t, answerLive(s, examID, ids[3], other(right[ids[3]])))
	assert.True(t, v.Failed, "the third mistake ends the exam")

	assert.Equal(t, fiber.StatusConflict, answerLive(s, examID, ids[4], right[ids[4]]).StatusCode, "a failed exam takes no more answers")
	v = readVerdict(t, answerLive(s, examID, ids[3], right[ids[3]]))
	assert.False(t, v.IsCorrect, "a repeated request gets the verdict on record")

	r := submitLive(t, s, examID)
	assert.Equal(t, 1, r.CorrectCount)
	assert.False(t, r.Passed)

	mistakes, _, err := s.Store.GetDueMistakes(context.Background(), s.UserID, false, "", "", 100)
	require.NoError(t, err)
	assert.Len(t, mistakes, 3, "questions never reached are not mistakes")
}

func TestE2E_LiveExamFirstAnswerIsFinal(t *testing.T) {
	s := setupE2ETest(t)
	examID, ids, right := startLiveExam(t, s)

	assert.Equal(t, fiber.StatusBadRequest, answerLive(s, examID, ids[0], "zzz").StatusCode, "an unknown choice is not recorded")

	require.False(t, readVerdict(t, answerLive(s, examID, ids[0], other(right[ids[0]]))).IsCorrect)
	v := readVerdict(t, answerLive(s, examID, ids[0], right[ids[0]]))
	assert.False(t, v.IsCorrect)
	assert.Equal(t, other(right[ids[0]]), v.SelectedChoiceID)
	assert.Equal(t, 1, v.MistakeCount)
}

func TestE2E_LiveExamPassesWithTwoMistakes(t *testing.T) {
	s := setupE2ETest(t)
	examID, ids, right := startLiveExam(t, s)
	for i, id := range ids {
		choice := right[id]
		if i < 2 {
			choice = other(choice)
		}
		assert.False(t, readVerdict(t, answerLive(s, examID, id, choice)).Failed)
	}
	r := submitLive(t, s, examID)
	assert.Equal(t, 18, r.CorrectCount)
	assert.True(t, r.Passed)
}

// Apps built for the older format change answers and expect no verdict.
func TestE2E_DefaultExamFormatStaysSilent(t *testing.T) {
	s := setupE2ETest(t)
	resp := s.doRequest("POST", "/v1/mock-exams", map[string]any{"packId": "uz-theory-2026-09", "locale": "uz-Latn-UZ"}, s.UserToken)
	var exam struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&exam))

	for _, choice := range []string{"b", "a"} {
		resp := answerLive(s, exam.ID, "sign-014", choice)
		require.Equal(t, fiber.StatusOK, resp.StatusCode)
		var v liveVerdict
		assert.Error(t, json.NewDecoder(resp.Body).Decode(&v), "no verdict in the body")
	}
	assert.Equal(t, 1, submitLive(t, s, exam.ID).CorrectCount, "the changed answer counts")
}
