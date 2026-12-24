package handler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/memory"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/avtofast/avtofast-back/pkg/logger"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeGateway struct {
	err    error
	event  domain.PaymentEvent
	asked  int
	back   string
	orders int64
}

func (g *fakeGateway) Checkout(_ context.Context, _ domain.Payment, back string) (int64, string, error) {
	g.orders++
	g.back = back
	return g.orders, "https://pay.example", g.err
}

func (g *fakeGateway) OrderStatus(context.Context, int64) (domain.PaymentEvent, error) {
	g.asked++
	return g.event, g.err
}

type plansStub map[int64]domain.Plan

func (s plansStub) GetPlan(_ context.Context, id int64) (*domain.Plan, error) {
	if p, ok := s[id]; ok {
		return &p, nil
	}
	return nil, errors.New("not found")
}

type shop struct {
	t       *testing.T
	app     *fiber.App
	mem     *memory.MemoryStore
	gateway *fakeGateway
	uc      *usecase.PaymentUsecase
	user    int64
}

func newShop(t *testing.T) *shop {
	s := &shop{t: t, mem: memory.New(), gateway: &fakeGateway{}, app: fiber.New()}
	u, err := s.mem.GetOrCreateByProvider(context.Background(), "telegram", "1", "", "", "Learner")
	require.NoError(t, err)
	s.user = u.ID
	log := logger.New(io.Discard, logger.LevelError)
	s.uc = usecase.NewPaymentUsecase(s.mem, s.gateway, plansStub{
		1: {ID: 1, Code: "week", DurationDays: 7, PriceUZS: 49000, Active: true},
		2: {ID: 2, Code: "old", DurationDays: 7, PriceUZS: 10, Active: false},
	}, s.mem, usecase.PaymentConfig{Providers: []string{"payme", "uzum"}, WebAppURL: "https://app.example", BotUsername: "bot"}, log)
	h := NewPaymentHandler(s.uc, "hook", log)
	auth := func(c *fiber.Ctx) error { c.Locals("userId", s.user); return c.Next() }
	s.app.Post("/payments", auth, h.Start)
	s.app.Get("/payments/:id", auth, h.Get)
	s.app.Post("/hook", h.Webhook)
	return s
}

func (s *shop) call(method, path, body string) (int, map[string]any) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := s.app.Test(req)
	require.NoError(s.t, err)
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (s *shop) buy() string {
	code, res := s.call("POST", "/payments", `{"planId":1,"provider":"payme"}`)
	require.Equal(s.t, 201, code)
	require.Equal(s.t, "https://pay.example", res["checkoutUrl"])
	return res["id"].(string)
}

func (s *shop) hook(id string, order, payment, state int, amount, secret string) int {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d:%d:%d:1793102400000", order, payment, state)
	code, _ := s.call("POST", "/hook", fmt.Sprintf(
		`{"external_id":%q,"order_id":%d,"payment_id":%d,"amount":%q,"state":%d,"provider":"payme","timestamp":1793102400000,"signature":%q}`,
		id, order, payment, amount, state, hex.EncodeToString(mac.Sum(nil))))
	return code
}

// daysLeft of Premium, rounded; 0 without it.
func (s *shop) daysLeft() int {
	e, _ := s.mem.GetByUserID(context.Background(), s.user)
	if e.Tier != domain.TierPremium || e.ExpiresAt == nil {
		return 0
	}
	return int(time.Until(*e.ExpiresAt).Hours()/24 + 0.5)
}

func TestWebhookGivesAndTakesPremium(t *testing.T) {
	s := newShop(t)
	id := s.buy()
	assert.Equal(t, "https://app.example/?payment="+id, s.gateway.back)
	assert.Equal(t, 0, s.daysLeft())

	assert.Equal(t, 401, s.hook(id, 1, 5, 2, "49000.00", "forged"))
	assert.Equal(t, 422, s.hook(id, 1, 5, 2, "100.00", "hook"), "paid less than the price")
	assert.Equal(t, 422, s.hook(id, 99, 5, 2, "49000.00", "hook"), "somebody else's order")
	assert.Equal(t, 404, s.hook("pay_none", 1, 5, 2, "49000.00", "hook"))
	assert.Equal(t, 200, s.hook(id, 1, 5, 1, "49000.00", "hook"), "still waiting")
	assert.Equal(t, 0, s.daysLeft())

	assert.Equal(t, 200, s.hook(id, 1, 5, 2, "49000.00", "hook"))
	assert.Equal(t, 200, s.hook(id, 1, 5, 2, "49000.00", "hook"), "a repeat")
	assert.Equal(t, 7, s.daysLeft())

	second := s.buy()
	assert.Equal(t, 200, s.hook(second, 2, 6, 2, "49000.00", "hook"))
	assert.Equal(t, 14, s.daysLeft(), "days add up")
	assert.Equal(t, 200, s.hook(second, 2, 6, -2, "49000.00", "hook"))
	assert.Equal(t, 7, s.daysLeft(), "a refund takes back its own days")
	assert.Equal(t, 200, s.hook(id, 1, 5, -2, "49000.00", "hook"))
	assert.Equal(t, 0, s.daysLeft())
}

func TestPaymentIsFoundWithoutTheWebhook(t *testing.T) {
	s := newShop(t)
	id := s.buy()
	s.gateway.event = domain.PaymentEvent{OrderID: 1, Status: domain.PaymentPending}
	_, res := s.call("GET", "/payments/"+id, "")
	assert.Equal(t, "pending", res["status"])
	_, _ = s.call("GET", "/payments/"+id, "")
	assert.Equal(t, 1, s.gateway.asked, "polling does not hammer the gateway")

	s.gateway.event = domain.PaymentEvent{OrderID: 1, GatewayPaymentID: 5, Status: domain.PaymentPaid, AmountUZS: 49000}
	s.uc.CheckPending(context.Background())
	_, res = s.call("GET", "/payments/"+id, "")
	assert.Equal(t, "paid", res["status"])
	assert.Equal(t, 200, s.hook(id, 1, 5, 2, "49000.00", "hook"), "the webhook arrives after all")
	assert.Equal(t, 7, s.daysLeft())
}

func TestWhoMayPayForWhat(t *testing.T) {
	s := newShop(t)
	id := s.buy()
	code := func(body string) int { c, _ := s.call("POST", "/payments", body); return c }
	assert.Equal(t, 400, code(`{"planId":1,"provider":"click"}`), "a provider that is switched off")
	assert.Equal(t, 400, code(`{"planId":2,"provider":"payme"}`), "a plan taken off sale")
	assert.Equal(t, 400, code(`{"planId":9,"provider":"payme"}`))

	assert.Equal(t, 201, code(`{"planId":1,"provider":"uzum","telegram":true}`))
	assert.Equal(t, "https://t.me/bot", s.gateway.back)

	s.gateway.err = errors.New("down")
	assert.Equal(t, 502, code(`{"planId":1,"provider":"payme"}`))

	guest, err := s.mem.GetOrCreateByProvider(context.Background(), "guest", "d", "", "", "Guest")
	require.NoError(t, err)
	s.user = guest.ID
	assert.Equal(t, 403, code(`{"planId":1,"provider":"payme"}`))
	c, _ := s.call("GET", "/payments/"+id, "")
	assert.Equal(t, 404, c, "another learner's payment")
}
