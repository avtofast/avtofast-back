package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
)

type BillingUsecase struct {
	entRepo    domain.EntitlementRepository
	deviceRepo domain.DeviceRepository
	opens      domain.ExplainerOpenRepository
}

func NewBillingUsecase(
	entRepo domain.EntitlementRepository,
	deviceRepo domain.DeviceRepository,
	opens domain.ExplainerOpenRepository,
) *BillingUsecase {
	return &BillingUsecase{entRepo: entRepo, deviceRepo: deviceRepo, opens: opens}
}

type EntitlementResponse struct {
	Tier      string          `json:"tier"`
	Status    string          `json:"status"`
	ProductID *string         `json:"productId"`
	ExpiresAt *string         `json:"expiresAt"`
	Features  map[string]bool `json:"features"`
	// Explainers says whether the audio and video explanations are open.
	Explainers domain.ExplainerAccess `json:"explainers"`
}

func (u *BillingUsecase) GetEntitlement(ctx context.Context, userID int64) (*EntitlementResponse, error) {
	ent, err := u.entRepo.GetByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}

	res := &EntitlementResponse{
		Tier:      ent.Tier,
		Status:    ent.Status,
		ProductID: ent.ProductID,
		Features:  ent.Features,
	}
	if ent.ExpiresAt != nil {
		str := ent.ExpiresAt.Format(time.RFC3339)
		res.ExpiresAt = &str
	}
	res.Explainers, err = u.explainerAccess(ctx, userID, ent)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// ExplainerAccess says whether this learner may open the explanations now.
func (u *BillingUsecase) ExplainerAccess(ctx context.Context, userID int64) (domain.ExplainerAccess, error) {
	res, err := u.GetEntitlement(ctx, userID)
	if err != nil {
		return domain.ExplainerAccess{}, err
	}
	return res.Explainers, nil
}

func (u *BillingUsecase) explainerAccess(ctx context.Context, userID int64, ent *domain.Entitlement) (domain.ExplainerAccess, error) {
	if ent.Tier == domain.TierPremium && ent.Status == "active" {
		return domain.NewExplainerAccess(true, domain.ExplainerUse{}), nil
	}
	use, err := u.opens.ExplainerUse(ctx, userID, domain.StartOfDay(time.Now()))
	if err != nil {
		return domain.ExplainerAccess{}, err
	}
	return domain.NewExplainerAccess(false, use), nil
}

// OpenedExplainers says which of these questions the learner has already
// opened for free.
func (u *BillingUsecase) OpenedExplainers(ctx context.Context, userID int64, questionIDs []string) (map[string]bool, error) {
	return u.opens.OpenedExplainers(ctx, userID, questionIDs)
}

// ErrExplainerLocked: the free questions are used up and there is no Premium.
var ErrExplainerLocked = errors.New("the free explanations are used up for now")

// OpenExplainer opens one question's explanations, taking it off the free
// allowance unless the learner has Premium, and returns what is left.
func (u *BillingUsecase) OpenExplainer(ctx context.Context, userID int64, questionID string) (domain.ExplainerAccess, error) {
	access, err := u.ExplainerAccess(ctx, userID)
	if err != nil || access.State == domain.ExplainerPremium {
		return access, err
	}
	open, err := u.opens.OpenExplainer(ctx, userID, questionID, domain.StartOfDay(time.Now()))
	if err != nil {
		return access, err
	}
	if !open {
		return access, ErrExplainerLocked
	}
	return u.ExplainerAccess(ctx, userID)
}

type BillingVerifyRequest struct {
	Platform      string `json:"platform"` // ios | android
	ReceiptData   string `json:"receiptData"`
	TransactionID string `json:"transactionId"`
	ProductID     string `json:"productId"`
}

// ErrPurchaseVerificationUnavailable: there is no store receipt check yet.
// Premium is granted only by a confirmed Payme / Click payment (webhook),
// never by a receipt the client hands in — an unchecked receipt was a free
// 30-day premium for anyone who asked.
var ErrPurchaseVerificationUnavailable = errors.New("purchase verification is not available; pay with Payme or Click")

func (u *BillingUsecase) VerifyPurchase(ctx context.Context, userID int64, req BillingVerifyRequest) (*EntitlementResponse, error) {
	if req.Platform == "" || req.ProductID == "" {
		return nil, errors.New("platform and productId are required")
	}
	return nil, ErrPurchaseVerificationUnavailable
}

func (u *BillingUsecase) RestorePurchases(ctx context.Context, userID int64) (*EntitlementResponse, error) {
	return u.GetEntitlement(ctx, userID)
}

type DevicePushTokenRequest struct {
	Platform   string  `json:"platform"` // ios | android
	PushToken  *string `json:"pushToken"`
	AppVersion string  `json:"appVersion"`
	Locale     string  `json:"locale"`
	Timezone   string  `json:"timezone"`
}

func (u *BillingUsecase) RegisterPushToken(ctx context.Context, userID int64, deviceID string, req DevicePushTokenRequest) error {
	if req.PushToken == nil {
		return u.deviceRepo.DeleteDeviceToken(ctx, deviceID)
	}

	device := &domain.Device{
		PublicID:   deviceID,
		UserID:     userID,
		Platform:   req.Platform,
		PushToken:  req.PushToken,
		AppVersion: req.AppVersion,
		Locale:     req.Locale,
		Timezone:   req.Timezone,
	}
	return u.deviceRepo.UpsertDevice(ctx, device)
}
