package domain

import (
	"context"
	"time"
)

// RoleAdmin runs the admin panel: students, results, questions and tariffs.
const RoleAdmin = "admin"

// Plan is a tariff a learner can buy.
type Plan struct {
	ID           int64  `json:"id"`
	Code         string `json:"code"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	DurationDays int    `json:"durationDays"`
	PriceUZS     int64  `json:"priceUzs"`
	Active       bool   `json:"active"`
	Highlight    bool   `json:"highlight"`
	SortOrder    int    `json:"sortOrder"`
}

// PlanPatch is a partial update; nil fields are left as they are.
type PlanPatch struct {
	Code         *string `json:"code"`
	Title        *string `json:"title"`
	Description  *string `json:"description"`
	DurationDays *int    `json:"durationDays"`
	PriceUZS     *int64  `json:"priceUzs"`
	Active       *bool   `json:"active"`
	Highlight    *bool   `json:"highlight"`
	SortOrder    *int    `json:"sortOrder"`
}

type AdminStats struct {
	Users struct {
		Total  int `json:"total"`
		Today  int `json:"today"`
		Last7d int `json:"last7d"`
	} `json:"users"`
	Active struct {
		Today  int `json:"today"`
		Last7d int `json:"last7d"`
	} `json:"active"`
	AnswersToday int `json:"answersToday"`
	Diagnostics  struct {
		Total              int     `json:"total"`
		AvgPassProbability float64 `json:"avgPassProbability"`
	} `json:"diagnostics"`
	MockExams struct {
		Total  int `json:"total"`
		Passed int `json:"passed"`
	} `json:"mockExams"`
	Subscriptions struct {
		Active int `json:"active"`
	} `json:"subscriptions"`
	Revenue struct {
		Last30d int64 `json:"last30d"`
		Total   int64 `json:"total"`
	} `json:"revenue"`
	Series []AdminDay `json:"series"`
}

type AdminDay struct {
	Day     string `json:"day"`
	Signups int    `json:"signups"`
	Active  int    `json:"active"`
	Answers int    `json:"answers"`
}

type AdminSubscription struct {
	Tier      string     `json:"tier"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

type AdminUser struct {
	ID              string            `json:"id"`
	InternalID      int64             `json:"-"`
	DisplayName     string            `json:"displayName"`
	Phone           *string           `json:"phone"`
	TelegramID      *int64            `json:"telegramId"`
	Provider        string            `json:"provider"`
	Role            string            `json:"role"`
	CreatedAt       time.Time         `json:"createdAt"`
	LastActiveAt    *time.Time        `json:"lastActiveAt"`
	Answered        int               `json:"answered"`
	Accuracy        float64           `json:"accuracy"`
	PassProbability *float64          `json:"passProbability"`
	Subscription    AdminSubscription `json:"subscription"`
}

type AdminSession struct {
	ID        string    `json:"id"`
	Mode      string    `json:"mode"`
	CreatedAt time.Time `json:"createdAt"`
	Total     int       `json:"total"`
	Answered  int       `json:"answered"`
	Correct   int       `json:"correct"`
}

type AdminMockExam struct {
	ID        string    `json:"id"`
	StartedAt time.Time `json:"startedAt"`
	Correct   int       `json:"correct"`
	Total     int       `json:"total"`
	Passed    bool      `json:"passed"`
}

type AdminResultUser struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

type AdminResult struct {
	ID              string          `json:"id"`
	Type            string          `json:"type"` // mock | diagnostic
	At              time.Time       `json:"at"`
	User            AdminResultUser `json:"user"`
	Correct         int             `json:"correct"`
	Total           int             `json:"total"`
	Passed          *bool           `json:"passed"`
	PassProbability *float64        `json:"passProbability"`
}

type AdminChoice struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type AdminQuestion struct {
	ID              string        `json:"id"`
	InternalID      int64         `json:"-"`
	Category        string        `json:"category"`
	Prompt          string        `json:"prompt"`
	ImageURL        *string       `json:"imageUrl"`
	Choices         []AdminChoice `json:"choices"`
	CorrectChoiceID string        `json:"correctChoiceId"`
	Explanation     string        `json:"explanation"`
	Reference       string        `json:"reference"`
	Status          string        `json:"status"`
	Attempts        int           `json:"attempts"`
	ErrorRate       float64       `json:"errorRate"`
	UpdatedAt       time.Time     `json:"updatedAt"`
}

// QuestionDraft is a question as the admin writes it.
type QuestionDraft struct {
	Category     string
	Prompt       string
	Choices      []string
	CorrectIndex int
	Explanation  string
	Reference    string
	ImageURL     *string // "" clears the image
}

// AdminPage is a page of a list.
type AdminPage struct {
	Page  int `json:"page"`
	Limit int `json:"limit"`
	Total int `json:"total"`
}

// AdminLoginTarget is an admin found by their login, and where to send the code.
type AdminLoginTarget struct {
	UserID      int64
	PublicID    string
	DisplayName string
	Role        string
	ChatID      int64
}

type AdminRepository interface {
	Stats(ctx context.Context) (*AdminStats, error)
	ListUsers(ctx context.Context, q string, limit, offset int) ([]AdminUser, int, error)
	GetUser(ctx context.Context, publicID string) (*AdminUser, error)
	RecentSessions(ctx context.Context, userID int64, limit int) ([]AdminSession, error)
	MockExams(ctx context.Context, userID int64, limit int) ([]AdminMockExam, error)
	ListResults(ctx context.Context, kind string, limit, offset int) ([]AdminResult, int, error)

	TopicQuestionCounts(ctx context.Context, packID string) (map[string]int, error)
	ListQuestions(ctx context.Context, packID, q, category, sort string, limit, offset int) ([]AdminQuestion, int, error)
	GetQuestion(ctx context.Context, publicID string) (*AdminQuestion, error)
	CreateQuestion(ctx context.Context, packID, publicID string, d QuestionDraft) error
	UpdateQuestion(ctx context.Context, publicID string, d QuestionDraft) error
	SetQuestionStatus(ctx context.Context, publicID, status string) error

	ListPlans(ctx context.Context, activeOnly bool) ([]Plan, error)
	GetPlan(ctx context.Context, id int64) (*Plan, error)
	CreatePlan(ctx context.Context, p *Plan) error
	UpdatePlan(ctx context.Context, id int64, patch PlanPatch) (*Plan, error)

	// GrantPremium extends a learner's premium by days and records why.
	GrantPremium(ctx context.Context, userID int64, days int, planID *int64, source, note string) (*AdminSubscription, error)

	FindAdminByLogin(ctx context.Context, login string) (*AdminLoginTarget, error)
	SaveLoginCode(ctx context.Context, userID int64, codeHash string, expiresAt time.Time) error
	// CheckLoginCode consumes the latest live code if it matches; a miss
	// counts an attempt.
	CheckLoginCode(ctx context.Context, userID int64, codeHash string, maxAttempts int) (bool, error)
	SetRole(ctx context.Context, userID int64, role string) error
}
