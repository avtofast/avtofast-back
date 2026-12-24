package postgres

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/config"
	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/id"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Runs against a migrated development database, and leaves nothing behind:
//
//	TEST_POSTGRES=1 go test ./internal/repository/postgres
func TestPaymentGivesAndTakesPremium(t *testing.T) {
	if os.Getenv("TEST_POSTGRES") == "" {
		t.Skip("TEST_POSTGRES is not set")
	}
	require.NoError(t, os.Chdir("../../.."))
	cfg, err := config.Load("")
	require.NoError(t, err)
	require.True(t, cfg.IsDevelopment())
	ctx := context.Background()
	db, err := NewPool(ctx, cfg)
	require.NoError(t, err)
	defer db.Pool.Close()

	repo, users, ents := NewPaymentRepository(db), NewUserRepository(db), NewEntitlementRepository(db)
	user, err := users.GetOrCreateByProvider(ctx, "telegram", id.New("test_"), "", "", "Payment test")
	require.NoError(t, err)
	defer func() { _, _ = db.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, user.ID) }()

	buy := func(order int64) string {
		p := &domain.Payment{PublicID: id.New(id.PrefixPayment), UserID: user.ID, PlanCode: "week", DurationDays: 7, AmountUZS: 49000, Provider: "payme", Status: domain.PaymentPending}
		require.NoError(t, db.Pool.QueryRow(ctx, `SELECT id FROM plans ORDER BY id LIMIT 1`).Scan(&p.PlanID))
		require.NoError(t, repo.CreatePayment(ctx, p))
		require.NoError(t, repo.SetPaymentOrder(ctx, p.PublicID, order))
		return p.PublicID
	}
	days := func() int {
		e, err := ents.GetByUserID(ctx, user.ID)
		require.NoError(t, err)
		if e.Tier != domain.TierPremium {
			return 0
		}
		return int(time.Until(*e.ExpiresAt).Hours()/24 + 0.5)
	}
	revenue := func() (sum int64) {
		require.NoError(t, db.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount_uzs), 0) FROM purchases WHERE user_id = $1`, user.ID).Scan(&sum))
		return sum
	}

	first := buy(1)
	paid := domain.PaymentEvent{OrderID: 1, GatewayPaymentID: 5, Status: domain.PaymentPaid, AmountUZS: 49000}
	// The webhook and the learner's own check at the same moment.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			p, err := repo.ApplyPaymentEvent(ctx, first, paid)
			assert.NoError(t, err)
			assert.Equal(t, domain.PaymentPaid, p.Status)
		})
	}
	wg.Wait()
	assert.Equal(t, 7, days())
	assert.Equal(t, int64(49000), revenue())

	second := buy(2)
	waiting, err := repo.PendingPayments(ctx, time.Now().Add(-time.Hour), 1000)
	require.NoError(t, err)
	found := false
	for _, p := range waiting {
		assert.NotEqual(t, first, p.PublicID)
		found = found || p.PublicID == second
	}
	assert.True(t, found)

	_, err = repo.ApplyPaymentEvent(ctx, second, domain.PaymentEvent{OrderID: 2, GatewayPaymentID: 6, Status: domain.PaymentPaid, AmountUZS: 1})
	assert.ErrorIs(t, err, domain.ErrPaymentAmountTooLow)
	_, err = repo.ApplyPaymentEvent(ctx, second, domain.PaymentEvent{OrderID: 2, GatewayPaymentID: 6, Status: domain.PaymentCancelled})
	require.NoError(t, err)
	_, err = repo.ApplyPaymentEvent(ctx, second, domain.PaymentEvent{OrderID: 2, GatewayPaymentID: 7, Status: domain.PaymentPaid, AmountUZS: 49000})
	require.NoError(t, err)
	assert.Equal(t, 14, days())

	for range 2 {
		p, err := repo.ApplyPaymentEvent(ctx, first, domain.PaymentEvent{OrderID: 1, GatewayPaymentID: 5, Status: domain.PaymentCancelled})
		require.NoError(t, err)
		assert.Equal(t, domain.PaymentRefunded, p.Status)
	}
	assert.Equal(t, 7, days())
	assert.Equal(t, int64(49000), revenue())

	_, err = repo.GetPayment(ctx, "pay_none")
	assert.ErrorIs(t, err, domain.ErrPaymentNotFound)
}
