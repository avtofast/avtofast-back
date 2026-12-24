package usecase

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/id"
	"github.com/avtofast/avtofast-back/pkg/logger"
)

var (
	// ErrSignInToPay: a guest account lives in one browser. Premium bought
	// on it would be lost with the browser's data.
	ErrSignInToPay     = errors.New("sign in before paying")
	ErrUnknownPlan     = errors.New("this plan is not on sale")
	ErrUnknownProvider = errors.New("this way to pay is not available")
	ErrGateway         = errors.New("the payment service did not answer")
)

// PlanSource finds a tariff by its id.
type PlanSource interface {
	GetPlan(ctx context.Context, id int64) (*domain.Plan, error)
}

type PaymentConfig struct {
	Providers []string
	// Where the payment page sends the learner afterwards.
	WebAppURL   string
	BotUsername string
}

type PaymentUsecase struct {
	repo    domain.PaymentRepository
	gateway domain.PaymentGateway
	plans   PlanSource
	users   domain.UserRepository
	cfg     PaymentConfig
	log     *logger.Logger

	mu      sync.Mutex
	checked map[string]time.Time
}

func NewPaymentUsecase(repo domain.PaymentRepository, gateway domain.PaymentGateway, plans PlanSource, users domain.UserRepository, cfg PaymentConfig, log *logger.Logger) *PaymentUsecase {
	return &PaymentUsecase{repo: repo, gateway: gateway, plans: plans, users: users, cfg: cfg, log: log, checked: map[string]time.Time{}}
}

type StartPaymentRequest struct {
	PlanID   int64  `json:"planId"`
	Provider string `json:"provider"`
	// Telegram: the learner is in the Mini App, so the payment page returns
	// them to the bot. A browser would open the site without their session.
	Telegram bool `json:"telegram"`
}

type PaymentResponse struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	CheckoutURL string `json:"checkoutUrl,omitempty"`
}

func (u *PaymentUsecase) Start(ctx context.Context, userID int64, req StartPaymentRequest) (*PaymentResponse, error) {
	user, err := u.users.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil || user.Provider == guestProvider {
		return nil, ErrSignInToPay
	}
	if !slices.Contains(u.cfg.Providers, req.Provider) {
		return nil, ErrUnknownProvider
	}
	plan, err := u.plans.GetPlan(ctx, req.PlanID)
	if err != nil || plan == nil || !plan.Active || plan.PriceUZS <= 0 {
		return nil, ErrUnknownPlan
	}

	p := &domain.Payment{
		PublicID:     id.New(id.PrefixPayment),
		UserID:       userID,
		PlanID:       plan.ID,
		PlanCode:     plan.Code,
		DurationDays: plan.DurationDays,
		AmountUZS:    plan.PriceUZS,
		Provider:     req.Provider,
		Status:       domain.PaymentPending,
	}
	if err := u.repo.CreatePayment(ctx, p); err != nil {
		return nil, err
	}
	back := u.cfg.WebAppURL + "/?payment=" + p.PublicID
	if req.Telegram {
		back = "https://t.me/" + u.cfg.BotUsername
	}
	orderID, checkoutURL, err := u.gateway.Checkout(ctx, *p, back)
	if err != nil {
		u.log.Error("payment: checkout failed", err, map[string]any{"payment": p.PublicID, "provider": p.Provider})
		return nil, ErrGateway
	}
	// Saved before the learner sees the page: a payment we cannot match to
	// an order could never be confirmed.
	if err := u.repo.SetPaymentOrder(ctx, p.PublicID, orderID); err != nil {
		return nil, err
	}
	return &PaymentResponse{ID: p.PublicID, Status: p.Status, CheckoutURL: checkoutURL}, nil
}

// checkEvery limits how often one waiting payment is asked about.
const checkEvery = 8 * time.Second

// Get is what the app polls after the payment page. The webhook normally
// arrives first; asking the gateway covers the times it does not.
func (u *PaymentUsecase) Get(ctx context.Context, userID int64, publicID string) (*PaymentResponse, error) {
	p, err := u.repo.GetPayment(ctx, publicID)
	if err != nil {
		return nil, err
	}
	if p.UserID != userID {
		return nil, domain.ErrPaymentNotFound
	}
	if p.Status == domain.PaymentPending && p.OrderID != 0 && u.mayCheck(publicID) {
		if fresh, err := u.check(ctx, *p); err != nil {
			u.log.Error("payment: status check failed", err, map[string]any{"payment": p.PublicID})
		} else {
			p = fresh
		}
	}
	return &PaymentResponse{ID: p.PublicID, Status: p.Status}, nil
}

func (u *PaymentUsecase) mayCheck(publicID string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	if now.Sub(u.checked[publicID]) < checkEvery {
		return false
	}
	if len(u.checked) > 1000 {
		clear(u.checked)
	}
	u.checked[publicID] = now
	return true
}

func (u *PaymentUsecase) check(ctx context.Context, p domain.Payment) (*domain.Payment, error) {
	ev, err := u.gateway.OrderStatus(ctx, p.OrderID)
	if err != nil {
		return nil, err
	}
	if ev.Status == domain.PaymentPending {
		return &p, nil
	}
	return u.Apply(ctx, p.PublicID, ev)
}

// Apply records what the gateway reported.
func (u *PaymentUsecase) Apply(ctx context.Context, publicID string, ev domain.PaymentEvent) (*domain.Payment, error) {
	p, err := u.repo.ApplyPaymentEvent(ctx, publicID, ev)
	if err != nil {
		return nil, err
	}
	u.log.Info("payment: "+p.Status, map[string]any{"payment": p.PublicID, "event": ev.Status, "order": ev.OrderID, "gatewayPayment": ev.GatewayPaymentID})
	return p, nil
}

// Watch asks about payments still waiting, so a lost webhook does not leave
// somebody who paid without Premium. Runs until ctx ends.
func (u *PaymentUsecase) Watch(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			u.CheckPending(ctx)
		}
	}
}

func (u *PaymentUsecase) CheckPending(ctx context.Context) {
	waiting, err := u.repo.PendingPayments(ctx, time.Now().Add(-24*time.Hour), 100)
	if err != nil {
		u.log.Error("payment: reading the waiting payments failed", err)
		return
	}
	for _, p := range waiting {
		if ctx.Err() != nil {
			return
		}
		if _, err := u.check(ctx, p); err != nil {
			u.log.Error("payment: status check failed", err, map[string]any{"payment": p.PublicID})
		}
	}
}
