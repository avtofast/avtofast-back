package domain

import "context"

// Translation review states. The Uzbek (Latin) bank is "official"; other
// languages start "machine" (AI-translated) and become "approved" once a
// person has checked them in the admin panel.
const (
	TranslationOfficial = "official"
	TranslationMachine  = "machine"
	TranslationApproved = "approved"
	// TranslationMissing is a filter value: no translation yet.
	TranslationMissing = "missing"
)

// TranslationText is one question's words in one language.
type TranslationText struct {
	Prompt      string   `json:"prompt"`
	Choices     []string `json:"choices"`
	Explanation string   `json:"explanation"`
}

// TranslationSource is a question to translate: the official text, choice
// ids in order so a translation keeps them.
type TranslationSource struct {
	QuestionID int64
	PublicID   string
	Category   string
	ChoiceIDs  []string
	Text       TranslationText
}

// Translator turns official Uzbek bank text into another language.
type Translator interface {
	Translate(ctx context.Context, locale string, src TranslationSource) (*TranslationText, error)
}

type TranslationProgress struct {
	Total    int `json:"total"`
	Missing  int `json:"missing"`
	Official int `json:"official"` // published by the exam's source (Prepdrive)
	Machine  int `json:"machine"`
	Approved int `json:"approved"`
}

type ReviewChoice struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type ReviewSide struct {
	Prompt      string         `json:"prompt"`
	Choices     []ReviewChoice `json:"choices"`
	Explanation string         `json:"explanation"`
}

// TranslationReviewItem is a question side by side: official and translated.
type TranslationReviewItem struct {
	QuestionID      string      `json:"questionId"`
	Category        string      `json:"category"`
	ImageURL        *string     `json:"imageUrl"`
	CorrectChoiceID string      `json:"correctChoiceId"`
	Status          string      `json:"status"` // missing | machine | approved
	Source          ReviewSide  `json:"source"`
	Target          *ReviewSide `json:"target"`
}

type TranslationRepository interface {
	// Untranslated lists official questions with no translation in locale.
	Untranslated(ctx context.Context, packID, locale string, limit int) ([]TranslationSource, error)
	SaveTranslation(ctx context.Context, questionID int64, locale string, t TranslationText, choiceIDs []string, status string, reviewerID *int64) error
	Progress(ctx context.Context, packID, locale string) (*TranslationProgress, error)
	ListForReview(ctx context.Context, packID, locale, status, q string, limit, offset int) ([]TranslationReviewItem, int, error)
	ReviewItem(ctx context.Context, publicID, locale string) (*TranslationReviewItem, error)
}
