package domain

import "time"

// SavedQuestion is a question the learner has saved, as a list shows it.
type SavedQuestion struct {
	ID       string        `json:"id"`
	Category string        `json:"category"`
	Prompt   string        `json:"prompt"`
	State    QuestionState `json:"state"`
	SavedAt  time.Time     `json:"savedAt"`
}
