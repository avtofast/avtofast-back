package usecase

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/translit"
)

// wrongs.json says of each wrong option why it is wrong: question, language,
// the option as the bank words it, our own words. Options are named by their
// text and not by their letter: the letters differ between the languages, and
// a reason whose option the bank has since reworded goes missing instead of
// showing up under another one.
//
//go:embed wrongs.json
var wrongsJSON []byte

type wrongTexts struct {
	Uz map[string]string `json:"uz"`
	Ru map[string]string `json:"ru"`
}

var wrongEntries = func() map[string]wrongTexts {
	entries := map[string]wrongTexts{}
	if err := json.Unmarshal(wrongsJSON, &entries); err != nil {
		panic("wrongs.json: " + err.Error())
	}
	return entries
}()

// whyWrong gives the reason for every wrong option by its ID, in the language
// the question is shown in, or nil unless there is one for each of them:
// nobody should spend a free opening on an option that turns out to have none.
func (e wrongTexts) whyWrong(q *domain.Question, locale string) map[string]string {
	latin := q.Translations[domain.LocaleUzLatn].Choices
	if q.Translations[locale].Prompt == "" {
		// Shown in Uzbek (Latin): see Question.Translation.
		locale = domain.LocaleUzLatn
	}
	switch locale {
	case domain.LocaleUzLatn:
		return reasons(latin, e.Uz, q.CorrectChoiceID)
	case domain.LocaleUzCyrl:
		texts := make(map[string]string, len(e.Uz))
		for option, why := range e.Uz {
			texts[translit.ToCyrillic(option)] = translit.ToCyrillic(why)
		}
		if res := reasons(q.Translations[locale].Choices, texts, q.CorrectChoiceID); res != nil {
			return res
		}
		// The bank spells some of its Cyrillic differently. Those options go
		// by the letter of the Latin ones, which is the same in the two.
		res := reasons(latin, e.Uz, q.CorrectChoiceID)
		for id, why := range res {
			res[id] = translit.ToCyrillic(why)
		}
		return res
	case domain.LocaleRu:
		return reasons(q.Translations[locale].Choices, e.Ru, q.CorrectChoiceID)
	}
	return nil
}

func reasons(choices []domain.ChoiceItem, texts map[string]string, correct string) map[string]string {
	res := make(map[string]string, len(choices))
	for _, c := range choices {
		if c.ID == correct {
			continue
		}
		why := texts[strings.TrimSpace(c.Text)]
		if why == "" {
			return nil
		}
		res[c.ID] = why
	}
	if len(res) == 0 {
		return nil
	}
	return res
}

// whyWrong gives, for the questions that have them, the reasons by option.
func (u *PracticeUsecase) whyWrong(ctx context.Context, questionIDs []string, locale string) (map[string]map[string]string, error) {
	var ids []string
	for _, id := range questionIDs {
		if _, ok := u.wrongs[id]; ok {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	questions, err := u.contentRepo.GetQuestionsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	res := make(map[string]map[string]string, len(questions))
	for _, q := range questions {
		if why := u.wrongs[q.PublicID].whyWrong(q, locale); why != nil {
			res[q.PublicID] = why
		}
	}
	return res, nil
}
