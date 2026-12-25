package domain

import (
	"context"
	"time"
)

// Without Premium a learner opens the spoken and filmed explanations of this
// many questions, on whatever days they like, and after those of one more
// question a day. Counted in questions, not days: somebody who signs up and
// comes back a week later still has all of them.
const (
	ExplainerFreeQuestions = 10
	ExplainerFreePerDay    = 1
)

// Why a learner can, or cannot, open one more question's explanations.
const (
	ExplainerPremium = "premium"
	ExplainerFree    = "free"
	ExplainerLocked  = "locked"
)

type ExplainerAccess struct {
	State string `json:"state"`
	// FreeLeft is how many more questions can be opened now, without Premium.
	FreeLeft int `json:"freeLeft"`
	// Daily: the first ones are used up, it is one a day from here.
	Daily bool `json:"daily"`
}

// ExplainerUse is how many questions a learner has opened for free: ever, and
// since the start of today.
type ExplainerUse struct {
	Total, Today int
}

// NewExplainerAccess applies the free allowance. A day on which one of the
// first ones was opened is not also a day for the daily one.
func NewExplainerAccess(premium bool, use ExplainerUse) ExplainerAccess {
	if premium {
		return ExplainerAccess{State: ExplainerPremium}
	}
	a := ExplainerAccess{State: ExplainerLocked, Daily: use.Total >= ExplainerFreeQuestions}
	if a.Daily {
		a.FreeLeft = max(0, ExplainerFreePerDay-use.Today)
	} else {
		a.FreeLeft = ExplainerFreeQuestions - use.Total
	}
	if a.FreeLeft > 0 {
		a.State = ExplainerFree
	}
	return a
}

// StartOfDay is when the learners' day began.
func StartOfDay(now time.Time) time.Time {
	local := now.In(LearnerZone)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, LearnerZone)
}

// ExplainerOpenRepository keeps the questions opened for free. today is the
// start of the learner's day.
type ExplainerOpenRepository interface {
	ExplainerUse(ctx context.Context, userID int64, today time.Time) (ExplainerUse, error)
	// OpenedExplainers says which of these questions are already open.
	OpenedExplainers(ctx context.Context, userID int64, questionIDs []string) (map[string]bool, error)
	// OpenExplainer opens a question if the allowance has room, and says
	// whether it is open. Two at once cannot both take the last one.
	OpenExplainer(ctx context.Context, userID int64, questionID string, today time.Time) (bool, error)
}

// ExplainerCatalog finds the spoken and the filmed explanation of a question,
// "" if there is none.
type ExplainerCatalog interface {
	AudioURL(questionID, locale string) string
	VideoURL(questionID, locale string) string
}

// SpokenLanguage is the language the explanations are read in for a locale,
// "" where they are not recorded. Uzbek sounds the same in either script.
func SpokenLanguage(locale string) string {
	switch locale {
	case LocaleUzLatn, LocaleUzCyrl:
		return "uz"
	case LocaleRu:
		return "ru"
	}
	return ""
}

// FilmedLanguages are the versions of a film to look for, best first. A film
// has words on screen, so Cyrillic Uzbek has its own; until that one is made
// the Latin film, with the same voice, stands in.
func FilmedLanguages(locale string) []string {
	switch locale {
	case LocaleUzLatn:
		return []string{"uz"}
	case LocaleUzCyrl:
		return []string{"oz", "uz"}
	case LocaleRu:
		return []string{"ru"}
	}
	return nil
}
