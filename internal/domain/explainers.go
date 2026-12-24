package domain

import "time"

// ExplainerTrialDays is how long everyone has the spoken and animated
// explanations for free. After that they are Premium.
const ExplainerTrialDays = 3

// ExplainerTrialFrom is when the trial was introduced. Learners who joined
// earlier start theirs then, not on the day they signed up.
var ExplainerTrialFrom = time.Date(2026, 12, 24, 0, 0, 0, 0, time.FixedZone("UZT", 5*60*60))

// Why a learner can, or cannot, open the explanations.
const (
	ExplainerPremium = "premium"
	ExplainerTrial   = "trial"
	ExplainerLocked  = "locked"
)

type ExplainerAccess struct {
	State       string    `json:"state"`
	TrialEndsAt time.Time `json:"trialEndsAt"`
}

// NewExplainerAccess applies the trial rule at one moment.
func NewExplainerAccess(premium bool, joined, now time.Time) ExplainerAccess {
	a := ExplainerAccess{
		State:       ExplainerLocked,
		TrialEndsAt: explainerTrialStart(joined).AddDate(0, 0, ExplainerTrialDays).UTC(),
	}
	switch {
	case premium:
		a.State = ExplainerPremium
	case now.Before(a.TrialEndsAt):
		a.State = ExplainerTrial
	}
	return a
}

// explainerTrialStart is when this learner's trial began.
func explainerTrialStart(joined time.Time) time.Time {
	if joined.Before(ExplainerTrialFrom) {
		return ExplainerTrialFrom
	}
	return joined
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
