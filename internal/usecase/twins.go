package usecase

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/translit"
)

// twins.json lists the pairs of "Egizak savollar". They are chosen by hand and
// the notes are our own words: likeness of text alone also finds pairs with
// nothing to tell apart.
//
//go:embed twins.json
var twinsJSON []byte

type twinText struct {
	Marks [2]string `json:"marks"`
	Note  string    `json:"note"`
}

type twinEntry struct {
	Questions   [2]string `json:"questions"`
	SamePicture bool      `json:"samePicture"`
	Uz          twinText  `json:"uz"`
	Ru          twinText  `json:"ru"`
}

var twinEntries = func() []twinEntry {
	var entries []twinEntry
	if err := json.Unmarshal(twinsJSON, &entries); err != nil {
		panic("twins.json: " + err.Error())
	}
	return entries
}()

func (e twinEntry) in(locale string) domain.TwinPair {
	text := e.Uz
	switch locale {
	case domain.LocaleRu:
		text = e.Ru
	case domain.LocaleUzCyrl:
		text.Note = translit.ToCyrillic(text.Note)
		for i, m := range text.Marks {
			text.Marks[i] = translit.ToCyrillic(m)
		}
	}
	return domain.TwinPair{Questions: e.Questions, SamePicture: e.SamePicture, Marks: text.Marks, Note: text.Note}
}

// Twins draws pairs of twin questions, each pair's two in a row: pairs with a
// wrong latest answer first, then those with a question never answered, then
// the longest unseen. A pair that is not whole in the learner's language is
// left out: side by side in two languages it shows nothing.
func (u *LearningUsecase) Twins(ctx context.Context, userID int64, packID, locale string, pairs int) ([]*domain.Question, []domain.TwinPair, error) {
	if u.learnRepo == nil {
		return nil, nil, ErrLearningUnavailable
	}
	records, err := u.learnRepo.QuestionRecords(ctx, userID, packID)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]domain.QuestionRecord, len(records))
	for _, r := range records {
		byID[r.PublicID] = r
	}

	type candidate struct {
		entry twinEntry
		turn  int
		// When the one of the two unseen longer was last answered.
		lastAt time.Time
	}
	var candidates []candidate
	var ids []string
	for _, e := range twinEntries {
		a, okA := byID[e.Questions[0]]
		b, okB := byID[e.Questions[1]]
		if !okA || !okB {
			continue
		}
		c := candidate{entry: e, turn: 2, lastAt: a.LastAt}
		if b.LastAt.Before(a.LastAt) {
			c.lastAt = b.LastAt
		}
		switch {
		case a.State() == domain.QuestionWrong || b.State() == domain.QuestionWrong:
			c.turn = 0
		case a.State() == domain.QuestionNew || b.State() == domain.QuestionNew:
			c.turn = 1
		}
		candidates = append(candidates, c)
		ids = append(ids, e.Questions[:]...)
	}
	if len(candidates) == 0 {
		return nil, nil, ErrNoQuestionsInState
	}
	rand.Shuffle(len(candidates), func(i, j int) { candidates[i], candidates[j] = candidates[j], candidates[i] })
	slices.SortStableFunc(candidates, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(a.turn, b.turn), a.lastAt.Compare(b.lastAt))
	})

	found, err := u.contentRepo.GetQuestionsByIDs(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	questions := make(map[string]*domain.Question, len(found))
	for _, q := range found {
		if q.Translations[locale].Prompt != "" {
			questions[q.PublicID] = q
		}
	}
	var qs []*domain.Question
	var out []domain.TwinPair
	for _, c := range candidates {
		a, b := questions[c.entry.Questions[0]], questions[c.entry.Questions[1]]
		if a == nil || b == nil {
			continue
		}
		qs = append(qs, a, b)
		if out = append(out, c.entry.in(locale)); len(out) == pairs {
			break
		}
	}
	if len(out) == 0 {
		return nil, nil, ErrNoQuestionsInState
	}
	return qs, out, nil
}

// twinsOf gives back the pairs of a "twins" session begun earlier.
func twinsOf(questions []*domain.Question, locale string) []domain.TwinPair {
	var pairs []domain.TwinPair
	for i := 0; i+1 < len(questions); i += 2 {
		for _, e := range twinEntries {
			if e.Questions == [2]string{questions[i].PublicID, questions[i+1].PublicID} {
				pairs = append(pairs, e.in(locale))
			}
		}
	}
	return pairs
}
