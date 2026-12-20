package usecase

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/avtofast/avtofast-back/internal/config"
	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/id"
	"github.com/avtofast/avtofast-back/pkg/jwt"
	"github.com/avtofast/avtofast-back/pkg/telegram"
)

// The admin panel's use cases. Admins sign in with a one-time code the
// Telegram bot sends them — no passwords to leak or reset.

const (
	adminCodeTTL       = 5 * time.Minute
	adminCodeAttempts  = 5
	adminTokenTTL      = 12 * time.Hour
	adminPackID        = "uz-theory-2026-09"
	maxUploadBytes     = 5 << 20
	questionIDPrefix   = "q_"
	defaultUploadsRoot = "./uploads"
)

var (
	ErrInvalidCode = errors.New("the code is wrong or has expired")
	ErrValidation  = errors.New("validation failed")
)

// ValidationError carries field messages the panel shows next to the form.
type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string { return "validation failed" }
func (e *ValidationError) Unwrap() error { return ErrValidation }

type AdminPanelUsecase struct {
	repo     domain.AdminRepository
	users    domain.UserRepository
	stats    domain.DashboardRepository
	learning *LearningUsecase
	tg       *telegram.Client // nil without a bot token: codes cannot be sent
	cfg      *config.Config
	uploads  string
}

func NewAdminPanelUsecase(repo domain.AdminRepository, users domain.UserRepository, stats domain.DashboardRepository,
	learning *LearningUsecase, tg *telegram.Client, cfg *config.Config) *AdminPanelUsecase {
	return &AdminPanelUsecase{repo: repo, users: users, stats: stats, learning: learning, tg: tg, cfg: cfg, uploads: defaultUploadsRoot}
}

func hashCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// RequestLoginCode sends a code to the admin the login names. It reports
// nothing about whether that admin exists.
func (u *AdminPanelUsecase) RequestLoginCode(ctx context.Context, login string) error {
	target, err := u.repo.FindAdminByLogin(ctx, login)
	if err != nil || target == nil || u.tg == nil {
		return nil
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	if err := u.repo.SaveLoginCode(ctx, target.UserID, hashCode(code), time.Now().Add(adminCodeTTL)); err != nil {
		return err
	}
	text := fmt.Sprintf("🔐 Avtofast Admin uchun kirish kodi: <code>%s</code>\n\n5 daqiqa amal qiladi. Agar siz so'ramagan bo'lsangiz, bu xabarni e'tiborsiz qoldiring.", code)
	return u.tg.SendMessage(ctx, target.ChatID, text, nil)
}

type AdminSession struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
	Admin     AdminInfo `json:"admin"`
}

type AdminInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
}

func (u *AdminPanelUsecase) VerifyLoginCode(ctx context.Context, login, code string) (*AdminSession, error) {
	code = strings.TrimSpace(code)
	target, err := u.repo.FindAdminByLogin(ctx, login)
	if err != nil || target == nil || len(code) != 6 {
		return nil, ErrInvalidCode
	}
	ok, err := u.repo.CheckLoginCode(ctx, target.UserID, hashCode(code), adminCodeAttempts)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrInvalidCode
	}
	token, err := jwt.GenerateTestToken(target.PublicID, target.Role, u.cfg.JWT.SecretKey, adminTokenTTL)
	if err != nil {
		return nil, err
	}
	return &AdminSession{
		Token:     token,
		ExpiresAt: time.Now().Add(adminTokenTTL).UTC(),
		Admin:     AdminInfo{ID: target.PublicID, DisplayName: target.DisplayName, Role: target.Role},
	}, nil
}

func (u *AdminPanelUsecase) Stats(ctx context.Context) (*domain.AdminStats, error) {
	return u.repo.Stats(ctx)
}

type Page[T any] struct {
	Items []T `json:"items"`
	domain.AdminPage
}

func pageBounds(page, limit, def int) (int, int, int) {
	if limit <= 0 || limit > 100 {
		limit = def
	}
	if page < 1 {
		page = 1
	}
	return page, limit, (page - 1) * limit
}

func (u *AdminPanelUsecase) Users(ctx context.Context, q string, page, limit int) (*Page[domain.AdminUser], error) {
	page, limit, offset := pageBounds(page, limit, 50)
	items, total, err := u.repo.ListUsers(ctx, q, limit, offset)
	if err != nil {
		return nil, err
	}
	return &Page[domain.AdminUser]{Items: items, AdminPage: domain.AdminPage{Page: page, Limit: limit, Total: total}}, nil
}

type AdminUserDetail struct {
	User       *domain.AdminUser `json:"user"`
	Onboarding *struct {
		TargetExamDate    string `json:"targetExamDate"`
		DailyQuestionGoal int    `json:"dailyQuestionGoal"`
	} `json:"onboarding"`
	Stats struct {
		XP                 int `json:"xp"`
		StreakDays         int `json:"streakDays"`
		Answered           int `json:"answered"`
		Correct            int `json:"correct"`
		CompletedMockExams int `json:"completedMockExams"`
		PassedMockExams    int `json:"passedMockExams"`
	} `json:"stats"`
	Learning struct {
		PassProbability *float64                  `json:"passProbability"`
		Groups          []domain.GroupMastery     `json:"groups"`
		Diagnostic      *domain.DiagnosticSummary `json:"diagnostic"`
	} `json:"learning"`
	RecentSessions []domain.AdminSession  `json:"recentSessions"`
	MockExams      []domain.AdminMockExam `json:"mockExams"`
}

func (u *AdminPanelUsecase) User(ctx context.Context, publicID string) (*AdminUserDetail, error) {
	user, err := u.repo.GetUser(ctx, publicID)
	if err != nil {
		return nil, err
	}
	d := &AdminUserDetail{User: user}
	if ob, err := u.users.GetOnboarding(ctx, user.InternalID); err == nil && ob != nil {
		d.Onboarding = &struct {
			TargetExamDate    string `json:"targetExamDate"`
			DailyQuestionGoal int    `json:"dailyQuestionGoal"`
		}{TargetExamDate: ob.TargetExamDate, DailyQuestionGoal: ob.DailyQuestionGoal}
	}
	if s, err := u.stats.GetUserStats(ctx, user.InternalID); err == nil && s != nil {
		d.Stats.XP, d.Stats.StreakDays = s.XP, s.StreakDays
		d.Stats.Answered, d.Stats.Correct = s.TotalAnswered, s.TotalCorrect
		d.Stats.CompletedMockExams, d.Stats.PassedMockExams = s.CompletedMockExams, s.PassedMockExams
	}
	if p, err := u.learning.Profile(ctx, user.InternalID, adminPackID); err == nil {
		d.Learning.PassProbability, d.Learning.Groups, d.Learning.Diagnostic = p.PassProbability, p.Groups, p.Diagnostic
	}
	if d.RecentSessions, err = u.repo.RecentSessions(ctx, user.InternalID, 20); err != nil {
		return nil, err
	}
	if d.MockExams, err = u.repo.MockExams(ctx, user.InternalID, 20); err != nil {
		return nil, err
	}
	return d, nil
}

// GrantSubscription gives premium by plan or by days (cash, support).
func (u *AdminPanelUsecase) GrantSubscription(ctx context.Context, userPublicID string, planID *int64, days int, note string) (*domain.AdminSubscription, error) {
	user, err := u.repo.GetUser(ctx, userPublicID)
	if err != nil {
		return nil, err
	}
	source := "admin_days"
	if planID != nil {
		plan, err := u.repo.GetPlan(ctx, *planID)
		if err != nil {
			return nil, &ValidationError{Fields: map[string]string{"planId": "Tarif topilmadi"}}
		}
		days, source = plan.DurationDays, "plan_"+plan.Code
	}
	if days < 1 || days > 730 {
		return nil, &ValidationError{Fields: map[string]string{"days": "1 dan 730 kungacha"}}
	}
	return u.repo.GrantPremium(ctx, user.InternalID, days, planID, source, strings.TrimSpace(note))
}

func (u *AdminPanelUsecase) Results(ctx context.Context, kind string, page, limit int) (*Page[domain.AdminResult], error) {
	if kind != "diagnostic" {
		kind = "mock"
	}
	page, limit, offset := pageBounds(page, limit, 50)
	items, total, err := u.repo.ListResults(ctx, kind, limit, offset)
	if err != nil {
		return nil, err
	}
	return &Page[domain.AdminResult]{Items: items, AdminPage: domain.AdminPage{Page: page, Limit: limit, Total: total}}, nil
}

type AdminTopicGroup struct {
	Key    string       `json:"key"`
	Title  string       `json:"title"`
	Topics []AdminTopic `json:"topics"`
}

type AdminTopic struct {
	Key           string `json:"key"`
	Title         string `json:"title"`
	Source        string `json:"source"`
	QuestionCount int    `json:"questionCount"`
}

func (u *AdminPanelUsecase) Topics(ctx context.Context) ([]AdminTopicGroup, error) {
	counts, err := u.repo.TopicQuestionCounts(ctx, adminPackID)
	if err != nil {
		return nil, err
	}
	var out []AdminTopicGroup
	for _, g := range domain.TopicGroups {
		group := AdminTopicGroup{Key: g.Key, Title: g.Title}
		for _, t := range domain.Topics {
			if t.Group == g.Key {
				group.Topics = append(group.Topics, AdminTopic{Key: t.Key, Title: t.Title, Source: t.Source, QuestionCount: counts[t.Key]})
			}
		}
		out = append(out, group)
	}
	return out, nil
}

func (u *AdminPanelUsecase) Questions(ctx context.Context, q, category, sort string, page, limit int) (*Page[domain.AdminQuestion], error) {
	page, limit, offset := pageBounds(page, limit, 30)
	items, total, err := u.repo.ListQuestions(ctx, adminPackID, q, category, sort, limit, offset)
	if err != nil {
		return nil, err
	}
	return &Page[domain.AdminQuestion]{Items: items, AdminPage: domain.AdminPage{Page: page, Limit: limit, Total: total}}, nil
}

func (u *AdminPanelUsecase) Question(ctx context.Context, publicID string) (*domain.AdminQuestion, error) {
	return u.repo.GetQuestion(ctx, publicID)
}

// QuestionInput is POST/PATCH body; for PATCH unset fields keep their value.
type QuestionInput struct {
	Category *string `json:"category"`
	Prompt   *string `json:"prompt"`
	Choices  *[]struct {
		Text string `json:"text"`
	} `json:"choices"`
	CorrectIndex *int    `json:"correctIndex"`
	Explanation  *string `json:"explanation"`
	Reference    *string `json:"reference"`
	ImageURL     *string `json:"imageUrl"`
}

var mediaPath = regexp.MustCompile(`^/(medias|uploads)/[A-Za-z0-9/_.\-]+$`)

func validateDraft(d domain.QuestionDraft) error {
	f := map[string]string{}
	if !domain.IsKnownCategory(d.Category) {
		f["category"] = "Mavzuni tanlang"
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(d.Prompt)); n < 5 || n > 2000 {
		f["prompt"] = "Savol matni 5–2000 belgi bo'lishi kerak"
	}
	if len(d.Choices) < 2 || len(d.Choices) > 6 {
		f["choices"] = "2 tadan 6 tagacha javob varianti kerak"
	} else {
		for _, c := range d.Choices {
			if n := utf8.RuneCountInString(strings.TrimSpace(c)); n == 0 || n > 500 {
				f["choices"] = "Har bir variant 1–500 belgi bo'lishi kerak"
				break
			}
		}
		if d.CorrectIndex < 0 || d.CorrectIndex >= len(d.Choices) {
			f["correctIndex"] = "To'g'ri javobni belgilang"
		}
	}
	if utf8.RuneCountInString(d.Explanation) > 4000 {
		f["explanation"] = "Izoh 4000 belgidan oshmasin"
	}
	if d.ImageURL != nil && *d.ImageURL != "" && (!mediaPath.MatchString(*d.ImageURL) || strings.Contains(*d.ImageURL, "..")) {
		f["imageUrl"] = "Rasm manzili noto'g'ri"
	}
	if len(f) > 0 {
		return &ValidationError{Fields: f}
	}
	return nil
}

func applyInput(d *domain.QuestionDraft, in QuestionInput) {
	if in.Category != nil {
		d.Category = *in.Category
	}
	if in.Prompt != nil {
		d.Prompt = strings.TrimSpace(*in.Prompt)
	}
	if in.Choices != nil {
		d.Choices = nil
		for _, c := range *in.Choices {
			d.Choices = append(d.Choices, strings.TrimSpace(c.Text))
		}
	}
	if in.CorrectIndex != nil {
		d.CorrectIndex = *in.CorrectIndex
	}
	if in.Explanation != nil {
		d.Explanation = strings.TrimSpace(*in.Explanation)
	}
	if in.Reference != nil {
		d.Reference = strings.TrimSpace(*in.Reference)
	}
	if in.ImageURL != nil {
		v := strings.TrimSpace(*in.ImageURL)
		d.ImageURL = &v
	}
}

func (u *AdminPanelUsecase) CreateQuestion(ctx context.Context, in QuestionInput) (*domain.AdminQuestion, error) {
	d := domain.QuestionDraft{CorrectIndex: -1}
	applyInput(&d, in)
	if err := validateDraft(d); err != nil {
		return nil, err
	}
	publicID := id.New(questionIDPrefix)
	if err := u.repo.CreateQuestion(ctx, adminPackID, publicID, d); err != nil {
		return nil, err
	}
	return u.repo.GetQuestion(ctx, publicID)
}

func (u *AdminPanelUsecase) UpdateQuestion(ctx context.Context, publicID string, in QuestionInput) (*domain.AdminQuestion, error) {
	cur, err := u.repo.GetQuestion(ctx, publicID)
	if err != nil {
		return nil, err
	}
	d := domain.QuestionDraft{Category: cur.Category, Prompt: cur.Prompt, Explanation: cur.Explanation, Reference: cur.Reference, ImageURL: cur.ImageURL}
	d.CorrectIndex = -1
	for i, c := range cur.Choices {
		d.Choices = append(d.Choices, c.Text)
		if c.ID == cur.CorrectChoiceID {
			d.CorrectIndex = i
		}
	}
	if (in.Choices == nil) != (in.CorrectIndex == nil) {
		return nil, &ValidationError{Fields: map[string]string{"choices": "Variantlar va to'g'ri javob birga yuboriladi"}}
	}
	applyInput(&d, in)
	if err := validateDraft(d); err != nil {
		return nil, err
	}
	if err := u.repo.UpdateQuestion(ctx, publicID, d); err != nil {
		return nil, err
	}
	return u.repo.GetQuestion(ctx, publicID)
}

func (u *AdminPanelUsecase) SetQuestionArchived(ctx context.Context, publicID string, archived bool) (string, error) {
	status := "published"
	if archived {
		status = "archived"
	}
	return status, u.repo.SetQuestionStatus(ctx, publicID, status)
}

// SaveMedia stores an uploaded question image under uploads/questions and
// returns the path it is served at.
func (u *AdminPanelUsecase) SaveMedia(data []byte) (string, error) {
	if len(data) == 0 || len(data) > maxUploadBytes {
		return "", &ValidationError{Fields: map[string]string{"file": "Rasm 5 MB dan oshmasin"}}
	}
	ext := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "image/gif": ".gif"}[http.DetectContentType(data)]
	if ext == "" {
		return "", &ValidationError{Fields: map[string]string{"file": "Faqat JPEG, PNG, WebP yoki GIF"}}
	}
	dir := filepath.Join(u.uploads, "questions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := "upload_" + strings.ToLower(id.New("")) + ext
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		return "", err
	}
	return "/medias/questions/" + name, nil
}

// --- Plans ---

var planCode = regexp.MustCompile(`^[a-z0-9_]{2,32}$`)

func validatePlan(p domain.Plan) error {
	f := map[string]string{}
	if !planCode.MatchString(p.Code) {
		f["code"] = "Kod: 2–32 ta kichik lotin harfi, raqam yoki _"
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(p.Title)); n == 0 || n > 64 {
		f["title"] = "Nomi 1–64 belgi"
	}
	if p.DurationDays < 1 || p.DurationDays > 730 {
		f["durationDays"] = "Muddat 1–730 kun"
	}
	if p.PriceUZS < 0 || p.PriceUZS > 100_000_000 {
		f["priceUzs"] = "Narx noto'g'ri"
	}
	if len(f) > 0 {
		return &ValidationError{Fields: f}
	}
	return nil
}

func (u *AdminPanelUsecase) Plans(ctx context.Context, activeOnly bool) ([]domain.Plan, error) {
	return u.repo.ListPlans(ctx, activeOnly)
}

func (u *AdminPanelUsecase) CreatePlan(ctx context.Context, p domain.Plan) (*domain.Plan, error) {
	p.Code, p.Title, p.Description = strings.TrimSpace(p.Code), strings.TrimSpace(p.Title), strings.TrimSpace(p.Description)
	if err := validatePlan(p); err != nil {
		return nil, err
	}
	if err := u.repo.CreatePlan(ctx, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (u *AdminPanelUsecase) UpdatePlan(ctx context.Context, planID int64, patch domain.PlanPatch) (*domain.Plan, error) {
	cur, err := u.repo.GetPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	next := *cur
	if patch.Code != nil {
		next.Code = strings.TrimSpace(*patch.Code)
		patch.Code = &next.Code
	}
	if patch.Title != nil {
		next.Title = strings.TrimSpace(*patch.Title)
		patch.Title = &next.Title
	}
	if patch.DurationDays != nil {
		next.DurationDays = *patch.DurationDays
	}
	if patch.PriceUZS != nil {
		next.PriceUZS = *patch.PriceUZS
	}
	if err := validatePlan(next); err != nil {
		return nil, err
	}
	return u.repo.UpdatePlan(ctx, planID, patch)
}
