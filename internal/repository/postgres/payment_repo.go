package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/id"
	"github.com/jackc/pgx/v5"
)

type PaymentRepository struct {
	db *DB
}

func NewPaymentRepository(db *DB) *PaymentRepository {
	return &PaymentRepository{db: db}
}

const paymentColumns = `id, public_id, user_id, plan_id, plan_code, duration_days, amount_uzs, provider, status,
	COALESCE(wlcm_order_id, 0), COALESCE(wlcm_payment_id, 0), created_at`

func scanPayment(row pgx.Row) (*domain.Payment, error) {
	var p domain.Payment
	err := row.Scan(&p.ID, &p.PublicID, &p.UserID, &p.PlanID, &p.PlanCode, &p.DurationDays, &p.AmountUZS, &p.Provider,
		&p.Status, &p.OrderID, &p.GatewayPaymentID, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrPaymentNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *PaymentRepository) CreatePayment(ctx context.Context, p *domain.Payment) error {
	return r.db.Pool.QueryRow(ctx, `INSERT INTO payments (public_id, user_id, plan_id, plan_code, duration_days, amount_uzs, provider, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id, created_at`,
		p.PublicID, p.UserID, p.PlanID, p.PlanCode, p.DurationDays, p.AmountUZS, p.Provider, p.Status).Scan(&p.ID, &p.CreatedAt)
}

func (r *PaymentRepository) SetPaymentOrder(ctx context.Context, publicID string, orderID int64) error {
	_, err := r.db.Pool.Exec(ctx, `UPDATE payments SET wlcm_order_id = $2, updated_at = NOW() WHERE public_id = $1`, publicID, orderID)
	return err
}

func (r *PaymentRepository) GetPayment(ctx context.Context, publicID string) (*domain.Payment, error) {
	return scanPayment(r.db.Pool.QueryRow(ctx, `SELECT `+paymentColumns+` FROM payments WHERE public_id = $1`, publicID))
}

func (r *PaymentRepository) PendingPayments(ctx context.Context, since time.Time, limit int) ([]domain.Payment, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT `+paymentColumns+` FROM payments
		WHERE status = 'pending' AND wlcm_order_id IS NOT NULL AND created_at > $1
		ORDER BY created_at DESC LIMIT $2`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Payment
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (r *PaymentRepository) ApplyPaymentEvent(ctx context.Context, publicID string, ev domain.PaymentEvent) (*domain.Payment, error) {
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Locked, so a webhook and the learner's own check cannot both grant.
	p, err := scanPayment(tx.QueryRow(ctx, `SELECT `+paymentColumns+` FROM payments WHERE public_id = $1 FOR UPDATE`, publicID))
	if err != nil {
		return nil, err
	}
	next, err := p.Next(ev)
	if err != nil || next == p.Status {
		return p, err
	}

	switch next {
	case domain.PaymentPaid:
		// Extend from the current expiry if it is still ahead, else from now.
		if _, err := tx.Exec(ctx, `
			INSERT INTO entitlements (user_id, tier, status, product_id, expires_at, features, updated_at)
			VALUES ($1, 'premium', 'active', $3, NOW() + make_interval(days => $2), '{}'::jsonb, NOW())
			ON CONFLICT (user_id) DO UPDATE SET
			    tier = 'premium', status = 'active', product_id = EXCLUDED.product_id,
			    expires_at = GREATEST(COALESCE(entitlements.expires_at, NOW()), NOW()) + make_interval(days => $2),
			    updated_at = NOW()`, p.UserID, p.DurationDays, p.PlanCode); err != nil {
			return nil, err
		}
		err = recordPayment(ctx, tx, p, ev, "", p.AmountUZS)
	case domain.PaymentRefunded:
		// Take back exactly the days this payment gave.
		if _, err := tx.Exec(ctx, `UPDATE entitlements SET expires_at = expires_at - make_interval(days => $2), updated_at = NOW()
			WHERE user_id = $1`, p.UserID, p.DurationDays); err != nil {
			return nil, err
		}
		err = recordPayment(ctx, tx, p, ev, "_refund", -p.AmountUZS)
	}
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `UPDATE payments SET status = $2::varchar, wlcm_payment_id = $3, updated_at = NOW(),
		paid_at = CASE WHEN $2::varchar = 'paid' THEN NOW() ELSE paid_at END WHERE id = $1`, p.ID, next, ev.GatewayPaymentID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	p.Status, p.GatewayPaymentID = next, ev.GatewayPaymentID
	return p, nil
}

// recordPayment writes the line the admin panel's revenue is summed from; a
// refund is a second, negative line.
func recordPayment(ctx context.Context, tx pgx.Tx, p *domain.Payment, ev domain.PaymentEvent, suffix string, amount int64) error {
	payload, _ := json.Marshal(map[string]any{"payment": p.PublicID, "provider": p.Provider, "orderId": ev.OrderID, "paid": ev.AmountUZS})
	_, err := tx.Exec(ctx, `INSERT INTO purchases (public_id, user_id, platform, transaction_id, product_id, raw_payload, plan_id, amount_uzs)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		id.New(id.PrefixPurchase), p.UserID, p.Provider, fmt.Sprintf("wlcm_%s_%d%s", p.PublicID, ev.GatewayPaymentID, suffix),
		p.PlanCode, string(payload), p.PlanID, amount)
	return err
}
