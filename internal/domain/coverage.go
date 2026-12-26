package domain

import "time"

// QuestionState is where a learner stands on one question, from their latest
// answers to it.
type QuestionState string

const (
	// QuestionNew: never answered.
	QuestionNew QuestionState = "new"
	// QuestionWrong: the latest answer was wrong.
	QuestionWrong QuestionState = "wrong"
	// QuestionOnce: the latest answer was right but not the one before it, or
	// there was none. With four choices or fewer it may have been a guess.
	QuestionOnce QuestionState = "once"
	// QuestionStrong: the latest two answers were both right.
	QuestionStrong QuestionState = "strong"
)

// QuestionRecord is one question of the bank and the learner's answers to it.
type QuestionRecord struct {
	QuestionID int64
	PublicID   string
	Category   string
	Answers    int
	// Whether the latest answer and the one before it were right.
	Last, Previous bool
	LastAt         time.Time
	// Set on saved questions only.
	SavedAt time.Time
}

func (r QuestionRecord) State() QuestionState {
	switch {
	case r.Answers == 0:
		return QuestionNew
	case !r.Last:
		return QuestionWrong
	case r.Answers > 1 && r.Previous:
		return QuestionStrong
	default:
		return QuestionOnce
	}
}

// CoverageCounts is how many questions are in each state. They add up to
// Total.
type CoverageCounts struct {
	Total  int `json:"total"`
	Strong int `json:"strong"`
	Once   int `json:"once"`
	Wrong  int `json:"wrong"`
	New    int `json:"new"`
}

func (c *CoverageCounts) add(s QuestionState) {
	c.Total++
	switch s {
	case QuestionStrong:
		c.Strong++
	case QuestionOnce:
		c.Once++
	case QuestionWrong:
		c.Wrong++
	default:
		c.New++
	}
}

type TopicCoverage struct {
	Category string `json:"category"`
	CoverageCounts
}

// Coverage is how much of the question bank the learner has worked through,
// whole and by topic.
type Coverage struct {
	CoverageCounts
	Topics []TopicCoverage `json:"topics"`
}

// NewCoverage counts the records. Topics come in syllabus order, any the
// syllabus does not list last; topics without questions are left out.
func NewCoverage(records []QuestionRecord) *Coverage {
	c := &Coverage{Topics: []TopicCoverage{}}
	byCategory := map[string]*CoverageCounts{}
	var found []string
	for _, r := range records {
		counts := byCategory[r.Category]
		if counts == nil {
			counts = &CoverageCounts{}
			byCategory[r.Category] = counts
			found = append(found, r.Category)
		}
		counts.add(r.State())
		c.add(r.State())
	}
	order := make([]string, 0, len(Topics)+len(found))
	for _, t := range Topics {
		order = append(order, t.Key)
	}
	for _, category := range append(order, found...) {
		if counts := byCategory[category]; counts != nil {
			c.Topics = append(c.Topics, TopicCoverage{Category: category, CoverageCounts: *counts})
			delete(byCategory, category)
		}
	}
	return c
}
