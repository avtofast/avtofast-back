package domain

// TwinPair is two questions that look alike and have different answers, in
// the learner's language.
type TwinPair struct {
	Questions [2]string `json:"questions"`
	// SamePicture: both questions show the same picture, so once is enough
	// when they stand side by side.
	SamePicture bool `json:"samePicture"`
	// Marks are the words that tell the two apart, as they stand in each
	// prompt; empty when only the pictures differ.
	Marks [2]string `json:"marks"`
	// Note says what the difference is.
	Note string `json:"note"`
}
