package usecase

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/id"
	"github.com/avtofast/avtofast-back/pkg/jwt"
)

// ErrAccountDeleted is returned when a session token names an account that no
// longer exists.
var ErrAccountDeleted = errors.New("account no longer exists")

type AuthUsecase struct {
	userRepo domain.UserRepository
	verifier jwt.TokenVerifier
}

func NewAuthUsecase(userRepo domain.UserRepository, verifier jwt.TokenVerifier) *AuthUsecase {
	return &AuthUsecase{
		userRepo: userRepo,
		verifier: verifier,
	}
}

func (u *AuthUsecase) Authenticate(ctx context.Context, tokenStr string) (*domain.User, error) {
	claims, err := u.verifier.Verify(tokenStr)
	if err != nil {
		return nil, err
	}

	// Tokens minted by SessionUsecase carry our own public id as the subject,
	// so the common path is a direct lookup. Anything else — a hand-signed
	// test or admin token — still resolves through the provider identity it
	// names, which is how those tokens worked before sessions existed.
	user, err := u.resolveUser(ctx, claims)
	if err != nil {
		return nil, err
	}

	// A token minted with an elevated role (cmd/token) acts with it for its
	// own lifetime only. It used to be written to the account, so one such
	// token — or one signed with a leaked secret — promoted the user forever.
	if claims.Role != "" && claims.Role != user.Role && claims.Role != domain.RoleUser {
		user.Role = claims.Role
	}

	return user, nil
}

func (u *AuthUsecase) resolveUser(ctx context.Context, claims *jwt.TokenClaims) (*domain.User, error) {
	if strings.HasPrefix(claims.Subject, id.PrefixUser) {
		user, err := u.userRepo.GetByPublicID(ctx, claims.Subject)
		if err != nil {
			return nil, err
		}
		if user == nil {
			// The account this session belongs to is gone — deleted by its
			// owner. Recreating it from the token's own claims would undo the
			// deletion and hand the caller a fresh account under the same id.
			return nil, ErrAccountDeleted
		}
		return user, nil
	}
	return u.userRepo.GetOrCreateByProvider(
		ctx,
		claims.Provider,
		claims.Subject,
		claims.Email,
		claims.Phone,
		claims.Email, // default display name to email or sub
	)
}

type ProfileUsecase struct {
	userRepo domain.UserRepository
	entRepo  domain.EntitlementRepository
}

func NewProfileUsecase(userRepo domain.UserRepository, entRepo domain.EntitlementRepository) *ProfileUsecase {
	return &ProfileUsecase{
		userRepo: userRepo,
		entRepo:  entRepo,
	}
}

type MeResponse struct {
	ID                  string                  `json:"id"`
	DisplayName         string                  `json:"displayName"`
	AvatarURL           *string                 `json:"avatarUrl"`
	OnboardingCompleted bool                    `json:"onboardingCompleted"`
	Onboarding          *domain.UserOnboarding  `json:"onboarding,omitempty"`
	Preferences         *domain.UserPreferences `json:"preferences,omitempty"`
	Entitlement         struct {
		Tier      string  `json:"tier"`
		ExpiresAt *string `json:"expiresAt"`
	} `json:"entitlement"`
}

func (u *ProfileUsecase) GetProfile(ctx context.Context, userID int64) (*MeResponse, error) {
	user, err := u.userRepo.GetByID(ctx, userID)
	if err != nil || user == nil {
		return nil, errors.New("user not found")
	}

	onboarding, _ := u.userRepo.GetOnboarding(ctx, userID)
	prefs, _ := u.userRepo.GetPreferences(ctx, userID)
	ent, _ := u.entRepo.GetByUserID(ctx, userID)

	res := &MeResponse{
		ID:                  user.PublicID,
		DisplayName:         user.DisplayName,
		AvatarURL:           user.AvatarURL,
		OnboardingCompleted: onboarding != nil && onboarding.Completed,
		Onboarding:          onboarding,
		Preferences:         prefs,
	}

	if ent != nil {
		res.Entitlement.Tier = ent.Tier
		if ent.ExpiresAt != nil {
			str := ent.ExpiresAt.Format("2006-01-02T15:04:05Z07:00")
			res.Entitlement.ExpiresAt = &str
		}
	} else {
		res.Entitlement.Tier = domain.TierFree
	}

	return res, nil
}

func (u *ProfileUsecase) UpdateProfile(ctx context.Context, userID int64, displayName *string, avatarURL *string) error {
	user, err := u.userRepo.GetByID(ctx, userID)
	if err != nil || user == nil {
		return errors.New("user not found")
	}
	if displayName != nil {
		user.DisplayName = *displayName
	}
	if avatarURL != nil {
		user.AvatarURL = avatarURL
	}
	return u.userRepo.Update(ctx, user)
}

func (u *ProfileUsecase) SaveOnboarding(ctx context.Context, userID int64, ob *domain.UserOnboarding) error {
	if ob.DailyQuestionGoal < 1 || ob.DailyQuestionGoal > 100 {
		return errors.New("dailyQuestionGoal must be between 1 and 100")
	}
	ob.UserID = userID
	return u.userRepo.SaveOnboarding(ctx, ob)
}

// SetDailyGoal changes only how much the learner wants to do a day. Somebody
// who skipped the onboarding gets the answers the app offers by default.
func (u *ProfileUsecase) SetDailyGoal(ctx context.Context, userID int64, questions int) (*domain.UserOnboarding, error) {
	saved, err := u.userRepo.GetOnboarding(ctx, userID)
	if err != nil {
		return nil, err
	}
	ob := domain.UserOnboarding{
		AcquisitionSource: "other",
		KnowledgeLevel:    "beginner",
		Locale:            domain.LocaleUzLatn,
		TargetExamDate:    time.Now().In(domain.LearnerZone).AddDate(0, 0, 21).Format("2006-01-02"),
	}
	if saved != nil {
		ob = *saved
	}
	ob.DailyQuestionGoal = questions
	if err := u.SaveOnboarding(ctx, userID, &ob); err != nil {
		return nil, err
	}
	return &ob, nil
}

func (u *ProfileUsecase) UpdatePreferences(ctx context.Context, userID int64, prefs *domain.UserPreferences) error {
	prefs.UserID = userID
	return u.userRepo.UpdatePreferences(ctx, prefs)
}

func (u *ProfileUsecase) GetNotificationPreferences(ctx context.Context, userID int64) (*domain.NotificationPreferences, error) {
	return u.userRepo.GetNotificationPreferences(ctx, userID)
}

func (u *ProfileUsecase) UpdateNotificationPreferences(ctx context.Context, userID int64, prefs *domain.NotificationPreferences) error {
	prefs.UserID = userID
	return u.userRepo.UpdateNotificationPreferences(ctx, prefs)
}

// DeleteAccount erases the account for good.
//
// It is a real delete, not a flag: App Store Review Guideline 5.1.1(v)
// requires an app that lets somebody create an account to let them destroy it
// from inside the app.
func (u *ProfileUsecase) DeleteAccount(ctx context.Context, userID int64) error {
	user, err := u.userRepo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if user == nil {
		return errors.New("user not found")
	}
	return u.userRepo.DeleteUser(ctx, userID)
}
