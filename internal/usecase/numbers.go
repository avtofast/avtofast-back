package usecase

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"math/rand/v2"
	"slices"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/translit"
)

// numbers.json lists "Raqamlar": the numbers of the Rules that exam questions
// ask for. The groups are made by hand and the wording is our own; each line
// names the questions of the bank it is taken from.
//
//go:embed numbers.json
var numbersJSON []byte

type localText struct {
	Uz string `json:"uz"`
	Ru string `json:"ru"`
}

func (t localText) in(locale string) string {
	switch locale {
	case domain.LocaleRu:
		return t.Ru
	case domain.LocaleUzCyrl:
		return translit.ToCyrillic(t.Uz)
	}
	return t.Uz
}

type numberGroup struct {
	ID       string    `json:"id"`
	Title    localText `json:"title"`
	Sections []struct {
		Title   localText `json:"title"`
		Numbers []struct {
			Value string    `json:"value"`
			Unit  localText `json:"unit"`
			Limit bool      `json:"limit"`
			Facts []struct {
				localText
				Questions []string `json:"questions"`
			} `json:"facts"`
		} `json:"numbers"`
	} `json:"sections"`
}

var numberGroups = func() []numberGroup {
	var groups []numberGroup
	if err := json.Unmarshal(numbersJSON, &groups); err != nil {
		panic("numbers.json: " + err.Error())
	}
	return groups
}()

func (g numberGroup) questions() []string {
	var ids []string
	for _, s := range g.Sections {
		for _, n := range s.Numbers {
			for _, f := range n.Facts {
				ids = append(ids, f.Questions...)
			}
		}
	}
	return ids
}

func (g numberGroup) in(locale string) domain.NumberGroup {
	out := domain.NumberGroup{ID: g.ID, Title: g.Title.in(locale)}
	for _, s := range g.Sections {
		section := domain.NumberSection{Title: s.Title.in(locale)}
		for _, n := range s.Numbers {
			card := domain.NumberCard{Value: n.Value, Unit: n.Unit.in(locale), Limit: n.Limit}
			for _, f := range n.Facts {
				card.Facts = append(card.Facts, f.in(locale))
			}
			section.Numbers = append(section.Numbers, card)
		}
		out.Sections = append(out.Sections, section)
	}
	return out
}

// numberQuestions loads the questions of the groups that the pack has in the
// learner's language, by their public ids.
func (u *LearningUsecase) numberQuestions(ctx context.Context, packID, locale string, groups []numberGroup) (map[string]*domain.Question, error) {
	var ids []string
	for _, g := range groups {
		ids = append(ids, g.questions()...)
	}
	found, err := u.contentRepo.GetQuestionsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	questions := make(map[string]*domain.Question, len(found))
	for _, q := range found {
		if q.PackID == packID && q.Status == "published" && q.Translations[locale].Prompt != "" {
			questions[q.PublicID] = q
		}
	}
	return questions, nil
}

// Numbers is the whole list of "Raqamlar".
func (u *LearningUsecase) Numbers(ctx context.Context, packID, locale string) ([]domain.NumberGroup, error) {
	questions, err := u.numberQuestions(ctx, packID, locale, numberGroups)
	if err != nil {
		return nil, err
	}
	out := make([]domain.NumberGroup, 0, len(numberGroups))
	for _, g := range numberGroups {
		group := g.in(locale)
		for _, id := range g.questions() {
			if questions[id] != nil {
				group.QuestionCount++
			}
		}
		out = append(out, group)
	}
	return out, nil
}

// NumberQuestions draws from the questions that ask for a number, of one group
// when it is given: those with a wrong latest answer first, then the ones
// never answered, then the longest unseen.
func (u *LearningUsecase) NumberQuestions(ctx context.Context, userID int64, packID, locale, group string, size int) ([]*domain.Question, error) {
	if u.learnRepo == nil {
		return nil, ErrLearningUnavailable
	}
	groups := numberGroups
	if group != "" {
		groups = slices.DeleteFunc(slices.Clone(groups), func(g numberGroup) bool { return g.ID != group })
	}
	if len(groups) == 0 {
		return nil, ErrNoQuestionsInState
	}
	questions, err := u.numberQuestions(ctx, packID, locale, groups)
	if err != nil {
		return nil, err
	}
	records, err := u.learnRepo.QuestionRecords(ctx, userID, packID)
	if err != nil {
		return nil, err
	}
	records = slices.DeleteFunc(records, func(r domain.QuestionRecord) bool { return questions[r.PublicID] == nil })
	if len(records) == 0 {
		return nil, ErrNoQuestionsInState
	}
	turn := func(r domain.QuestionRecord) int {
		switch r.State() {
		case domain.QuestionWrong:
			return 0
		case domain.QuestionNew:
			return 1
		}
		return 2
	}
	rand.Shuffle(len(records), func(i, j int) { records[i], records[j] = records[j], records[i] })
	slices.SortStableFunc(records, func(a, b domain.QuestionRecord) int {
		return cmp.Or(cmp.Compare(turn(a), turn(b)), a.LastAt.Compare(b.LastAt))
	})
	out := make([]*domain.Question, 0, size)
	for _, r := range records[:min(len(records), size)] {
		out = append(out, questions[r.PublicID])
	}
	return out, nil
}
