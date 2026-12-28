package usecase

import (
	"context"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/avtofast/avtofast-back/internal/config"
	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/memory"
	"github.com/avtofast/avtofast-back/internal/repository/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWrongTexts(t *testing.T) {
	require.NotEmpty(t, wrongEntries)
	for id, e := range wrongEntries {
		require.NotEmpty(t, e.Uz, id)
		for _, texts := range []map[string]string{e.Uz, e.Ru} {
			for option, why := range texts {
				assert.Equal(t, strings.TrimSpace(option), option, id)
				assert.Equal(t, strings.TrimSpace(why), why, id)
				n := utf8.RuneCountInString(why)
				assert.True(t, n >= 20 && n <= 200, "%s %q: %d characters", id, option, n)
			}
		}
	}
}

func TestWhyWrongIsWholeOrNothing(t *testing.T) {
	question := func(correct string, texts map[string][]string) *domain.Question {
		q := &domain.Question{CorrectChoiceID: correct, Translations: map[string]domain.QuestionTranslationData{}}
		for locale, options := range texts {
			tr := domain.QuestionTranslationData{Prompt: "?"}
			for i, o := range options {
				tr.Choices = append(tr.Choices, domain.ChoiceItem{ID: string(rune('a' + i)), Text: o})
			}
			q.Translations[locale] = tr
		}
		return q
	}
	const uz, oz, ru = domain.LocaleUzLatn, domain.LocaleUzCyrl, domain.LocaleRu
	e := wrongTexts{Uz: map[string]string{"2 m": "Kam.", "6 m": "Ko'p."}, Ru: map[string]string{"2 м": "Мало.", "6 м": "Много."}}
	bank := map[string][]string{uz: {"2 m", "4 m ", "6 m"}, oz: {"2 м", "4 м", "6 м"}, ru: {"6 м", "4 м", "2 м"}}

	q := question("b", bank)
	assert.Equal(t, map[string]string{"a": "Kam.", "c": "Ko'p."}, e.whyWrong(q, uz))
	assert.Equal(t, map[string]string{"a": "Кам.", "c": "Кўп."}, e.whyWrong(q, oz))
	assert.Equal(t, map[string]string{"a": "Много.", "c": "Мало."}, e.whyWrong(q, ru), "other letters in Russian")

	assert.Nil(t, e.whyWrong(question("a", bank), uz), "the bank changed the right answer")
	assert.Nil(t, wrongTexts{}.whyWrong(q, uz))
	assert.Nil(t, wrongTexts{Uz: e.Uz}.whyWrong(q, ru), "not written in Russian yet")

	bank[oz] = []string{"6 м", "4 м", "2 м"}
	assert.Equal(t, map[string]string{"a": "Кўп.", "c": "Кам."}, e.whyWrong(question("b", bank), oz), "the text comes before the letter")
	bank[oz] = []string{"2 метр", "4 метр", "6 метр"}
	assert.Equal(t, map[string]string{"a": "Кам.", "c": "Кўп."}, e.whyWrong(question("b", bank), oz), "spelled differently: by the letter")

	delete(bank, ru)
	assert.Equal(t, map[string]string{"a": "Kam.", "c": "Ko'p."}, e.whyWrong(question("b", bank), ru), "shown in Uzbek for want of a translation")
}

type nothingRecorded struct{}

func (nothingRecorded) AudioURL(string, string) string { return "" }
func (nothingRecorded) VideoURL(string, string) string { return "" }

func TestWhyWrongOpensLikeTheAudio(t *testing.T) {
	ctx := context.Background()
	mem := memory.New()
	require.NoError(t, mem.CreatePack(ctx, &domain.QuestionPack{PackID: "p", Version: "1", Status: "published", Locales: []string{domain.LocaleUzLatn}}))
	for _, id := range []string{"q-1", "q-2"} {
		require.NoError(t, mem.CreateQuestion(ctx, &domain.Question{
			PublicID: id, PackID: "p", ContentVersion: "1", Category: domain.CategoryRoadSigns, CorrectChoiceID: "a", Status: "published",
			Translations: map[string]domain.QuestionTranslationData{domain.LocaleUzLatn: {
				Prompt: "Savol?", Choices: []domain.ChoiceItem{{ID: "a", Text: "Ha", Position: 1}, {ID: "b", Text: "Yo'q", Position: 2}},
			}},
		}))
	}
	user, err := mem.GetOrCreateByProvider(ctx, "telegram", "7", "", "", "Learner")
	require.NoError(t, err)

	uc := NewPracticeUsecase(mem, mem, mem, mem, mem)
	uc.SetExplainers(nothingRecorded{}, NewBillingUsecase(mem, mem, mem))
	uc.wrongs = map[string]wrongTexts{"q-1": {Uz: map[string]string{"Yo'q": "Chunki ha."}}}
	question := func(id string) domain.ClientQuestionPayload {
		s, err := uc.CreateSession(ctx, user.ID, CreatePracticeSessionRequest{
			Mode: domain.PracticeModeAdaptive, PackID: "p", Locale: domain.LocaleUzLatn, QuestionCount: 2,
		})
		require.NoError(t, err)
		for _, q := range s.Questions {
			if q.ID == id {
				return q
			}
		}
		t.Fatal("no question", id)
		return domain.ClientQuestionPayload{}
	}

	assert.True(t, question("q-1").WhyWrongLocked)
	assert.Empty(t, question("q-1").WhyWrong, "not given away before it is opened")
	assert.False(t, question("q-2").WhyWrongLocked)

	for range 2 {
		res, err := uc.OpenExplainer(ctx, user.ID, "q-1", domain.LocaleUzLatn)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"b": "Chunki ha."}, res.WhyWrong)
		assert.Equal(t, domain.ExplainerFreeQuestions-1, res.Access.FreeLeft)
	}
	assert.Equal(t, map[string]string{"b": "Chunki ha."}, question("q-1").WhyWrong)
	assert.False(t, question("q-1").WhyWrongLocked)

	_, err = uc.OpenExplainer(ctx, user.ID, "q-2", domain.LocaleUzLatn)
	require.ErrorIs(t, err, ErrNoExplainer)
	_, err = uc.OpenExplainer(ctx, user.ID, "gone", domain.LocaleUzLatn)
	require.ErrorIs(t, err, ErrNoExplainer)

	// An exam's result says it only for an option that was chosen and wrong.
	exams := NewMockExamUsecase(mem, mem, mem, mem, nil)
	exams.SetExplainers(uc)
	exam := &domain.MockExam{UserID: user.ID, Locale: domain.LocaleUzLatn}
	exam.Questions, err = mem.GetQuestionsByIDs(ctx, []string{"q-1"})
	require.NoError(t, err)
	for _, c := range []struct {
		choice string
		want   map[string]string
	}{{"b", map[string]string{"b": "Chunki ha."}}, {"", nil}, {"a", nil}} {
		reviews := []domain.MockExamQuestionReview{{SelectedChoiceID: c.choice, IsCorrect: c.choice == "a"}}
		exams.addWhyWrong(ctx, exam, reviews)
		assert.Equal(t, c.want, reviews[0].WhyWrong, "chose %q", c.choice)
	}
}

// Every text still belongs to an option of the bank, in all three spellings:
//
//	TEST_POSTGRES=1 go test ./internal/usecase
func TestWrongTextsMatchTheBank(t *testing.T) {
	if os.Getenv("TEST_POSTGRES") == "" {
		t.Skip("TEST_POSTGRES is not set")
	}
	t.Chdir("../..")
	cfg, err := config.Load("")
	require.NoError(t, err)
	require.True(t, cfg.IsDevelopment())
	ctx := context.Background()
	db, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	defer db.Pool.Close()

	ids := make([]string, 0, len(wrongEntries))
	for id := range wrongEntries {
		ids = append(ids, id)
	}
	questions, err := postgres.NewContentRepository(db).GetQuestionsByIDs(ctx, ids)
	require.NoError(t, err)
	require.Len(t, questions, len(ids))
	for _, q := range questions {
		e := wrongEntries[q.PublicID]
		for _, locale := range []string{domain.LocaleUzLatn, domain.LocaleUzCyrl, domain.LocaleRu} {
			choices := q.Translations[locale].Choices
			if len(choices) == 0 || locale == domain.LocaleRu && len(e.Ru) == 0 {
				continue
			}
			assert.Len(t, e.whyWrong(q, locale), len(choices)-1, "%s %s", q.PublicID, locale)
		}
	}
}
