package domain

// NumberGroup is one group of "Raqamlar", such as the speeds: every number of
// the Rules in it, each with the cases it belongs to, in the learner's
// language.
type NumberGroup struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// QuestionCount is how many exam questions ask for these numbers.
	QuestionCount int             `json:"questionCount"`
	Sections      []NumberSection `json:"sections"`
}

// NumberSection is the numbers of one kind, smallest first.
type NumberSection struct {
	Title   string       `json:"title"`
	Numbers []NumberCard `json:"numbers"`
}

// NumberCard is one number and the cases it belongs to.
type NumberCard struct {
	Value string `json:"value"`
	Unit  string `json:"unit"`
	// Limit: the most that is allowed, like the number on a speed limit sign.
	Limit bool     `json:"limit,omitempty"`
	Facts []string `json:"facts"`
}
