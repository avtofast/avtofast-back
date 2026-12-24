package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/id"
	"github.com/jackc/pgx/v5"
)

type CardPaymentRepository struct {
	db *DB
}

func NewCardPaymentRepository(db *DB) *CardPaymentRepository {
	return &CardPaymentRepository{db: db}
}

func (r *CardPaymentRepository) Card(ctx context.Context) (*domain.PaymentCard, error) {
	var c domain.PaymentCard
	err := r.db.Pool.QueryRow(ctx, `SELECT number, holder FROM payment_card`).Scan(&c.Number, &c.Holder)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *CardPaymentRepository) SetCard(ctx context.Context, c domain.PaymentCard) error {
	_, err := r.db.Pool.Exec(ctx, `INSERT INTO payment_card (id, number, holder) VALUES (1, $1, $2)
		ON CONFLICT (id) DO UPDATE SET number = EXCLUDED.number, holder = EXCLUDED.holder, updated_at = NOW()`, c.Number, c.Holder)
	return err
}

const cardPaymentSelect = `SELECT p.public_id, p.user_id, u.public_id, u.display_name, COALESCE(b.username, ''), u.phone,
	p.plan_code, p.duration_days, p.amount_uzs, p.status, p.receipt_mime, p.receipt_at,
	p.receipt_unique <> '' AND EXISTS (SELECT 1 FROM card_payments o WHERE o.receipt_unique = p.receipt_unique AND o.id <> p.id),
	p.reject_reason, p.decided_at, p.created_at, p.receipt_file,
	COALESCE(b.chat_id, 0), COALESCE(up.locale, ''), COALESCE(b.language_code, ''),
	CASE WHEN e.tier = 'premium' AND e.expires_at > NOW() THEN e.expires_at END
	FROM card_payments p
	JOIN users u ON u.id = p.user_id
	LEFT JOIN bot_users b ON b.user_id = p.user_id
	LEFT JOIN user_preferences up ON up.user_id = p.user_id
	LEFT JOIN entitlements e ON e.user_id = p.user_id `

func scanCardPayment(row pgx.Row) (*domain.CardPayment, error) {
	var p domain.CardPayment
	err := row.Scan(&p.ID, &p.UserID, &p.User.ID, &p.User.DisplayName, &p.Username, &p.Phone,
		&p.PlanCode, &p.DurationDays, &p.AmountUZS, &p.Status, &p.ReceiptMime, &p.ReceiptAt, &p.ReceiptReused,
		&p.RejectReason, &p.DecidedAt, &p.CreatedAt, &p.ReceiptFile, &p.ChatID, &p.Locale, &p.TelegramLang, &p.PremiumUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrCardPaymentNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *CardPaymentRepository) Get(ctx context.Context, publicID string) (*domain.CardPayment, error) {
	return scanCardPayment(r.db.Pool.QueryRow(ctx, cardPaymentSelect+`WHERE p.public_id = $1`, publicID))
}

func (r *CardPaymentRepository) Latest(ctx context.Context, userID int64) (*domain.CardPayment, error) {
	p, err := scanCardPayment(r.db.Pool.QueryRow(ctx, cardPaymentSelect+`WHERE p.user_id = $1 ORDER BY p.id DESC LIMIT 1`, userID))
	if errors.Is(err, domain.ErrCardPaymentNotFound) {
		return nil, nil
	}
	return p, err
}

func (r *CardPaymentRepository) Request(ctx context.Context, userID int64, plan domain.Plan) (*domain.CardPayment, error) {
	var publicID string
	// The conflict is with the learner's open request. One in review is left
	// alone, and then nothing comes back.
	err := r.db.Pool.QueryRow(ctx, `INSERT INTO card_payments (public_id, user_id, plan_id, plan_code, duration_days, amount_uzs)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id) WHERE status IN ('waiting', 'review') DO UPDATE SET
		    plan_id = EXCLUDED.plan_id, plan_code = EXCLUDED.plan_code, duration_days = EXCLUDED.duration_days,
		    amount_uzs = EXCLUDED.amount_uzs, updated_at = NOW()
		    WHERE card_payments.status = 'waiting'
		RETURNING public_id`,
		id.New(id.PrefixCardPay), userID, plan.ID, plan.Code, plan.DurationDays, plan.PriceUZS).Scan(&publicID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrReceiptInReview
	}
	if err != nil {
		return nil, err
	}
	return r.Get(ctx, publicID)
}

func (r *CardPaymentRepository) AttachReceipt(ctx context.Context, userID int64, rc domain.Receipt) (*domain.CardPayment, error) {
	// The newest request is the one being paid for.
	var rowID int64
	var publicID, status string
	err := r.db.Pool.QueryRow(ctx, `SELECT id, public_id, status FROM card_payments WHERE user_id = $1 ORDER BY id DESC LIMIT 1`, userID).
		Scan(&rowID, &publicID, &status)
	if errors.Is(err, pgx.ErrNoRows) || status == domain.CardApproved {
		return nil, domain.ErrCardPaymentNotFound
	}
	if err != nil {
		return nil, err
	}
	tag, err := r.db.Pool.Exec(ctx, `UPDATE card_payments SET status = 'review', receipt_file = $2, receipt_unique = $3, receipt_mime = $4,
		receipt_at = NOW(), reject_reason = '', decided_by = NULL, decided_at = NULL, updated_at = NOW()
		WHERE id = $1 AND status IN ('waiting', 'rejected')`, rowID, rc.FileID, rc.UniqueID, rc.Mime)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, domain.ErrReceiptInReview
	}
	return r.Get(ctx, publicID)
}

func (r *CardPaymentRepository) List(ctx context.Context, status string, limit, offset int) ([]domain.CardPayment, int, error) {
	var total int
	if err := r.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM card_payments WHERE status = $1`, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	// Receipts to check: the longest waiting first. The rest: newest first.
	order := `p.updated_at DESC, p.id DESC`
	if status == domain.CardReview {
		order = `p.receipt_at, p.id`
	}
	rows, err := r.db.Pool.Query(ctx, cardPaymentSelect+`WHERE p.status = $1 ORDER BY `+order+` LIMIT $2 OFFSET $3`, status, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []domain.CardPayment{}
	for rows.Next() {
		p, err := scanCardPayment(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *p)
	}
	return out, total, rows.Err()
}

func (r *CardPaymentRepository) Counts(ctx context.Context) (map[string]int, error) {
	out := map[string]int{domain.CardWaiting: 0, domain.CardReview: 0, domain.CardApproved: 0, domain.CardRejected: 0}
	rows, err := r.db.Pool.Query(ctx, `SELECT status, COUNT(*) FROM card_payments GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = n
	}
	return out, rows.Err()
}

func (r *CardPaymentRepository) Approve(ctx context.Context, publicID string, adminID int64) (*domain.CardPayment, error) {
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// The update locks the row: of two admins pressing at once, one grants.
	var userID, planID, amount int64
	var days int
	var planCode string
	err = tx.QueryRow(ctx, `UPDATE card_payments SET status = 'approved', reject_reason = '', decided_by = $2, decided_at = NOW(), updated_at = NOW()
		WHERE public_id = $1 AND status <> 'approved'
		RETURNING user_id, plan_id, plan_code, duration_days, amount_uzs`, publicID, adminID).Scan(&userID, &planID, &planCode, &days, &amount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, r.missingOrDecided(ctx, publicID)
	}
	if err != nil {
		return nil, err
	}
	// Extend from the current expiry if it is still ahead, else from now.
	if _, err := tx.Exec(ctx, `
		INSERT INTO entitlements (user_id, tier, status, product_id, expires_at, features, updated_at)
		VALUES ($1, 'premium', 'active', $3, NOW() + make_interval(days => $2), '{}'::jsonb, NOW())
		ON CONFLICT (user_id) DO UPDATE SET
		    tier = 'premium', status = 'active', product_id = EXCLUDED.product_id,
		    expires_at = GREATEST(COALESCE(entitlements.expires_at, NOW()), NOW()) + make_interval(days => $2),
		    updated_at = NOW()`, userID, days, planCode); err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(map[string]any{"cardPayment": publicID, "approvedBy": adminID})
	if _, err := tx.Exec(ctx, `INSERT INTO purchases (public_id, user_id, platform, transaction_id, product_id, raw_payload, plan_id, amount_uzs)
		VALUES ($1, $2, 'card', $3, $4, $5, $6, $7)`,
		id.New(id.PrefixPurchase), userID, "card_"+publicID, planCode, string(payload), planID, amount); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return r.Get(ctx, publicID)
}

func (r *CardPaymentRepository) Reject(ctx context.Context, publicID string, adminID int64, reason string) (*domain.CardPayment, error) {
	tag, err := r.db.Pool.Exec(ctx, `UPDATE card_payments SET status = 'rejected', reject_reason = $3, decided_by = $2, decided_at = NOW(), updated_at = NOW()
		WHERE public_id = $1 AND status IN ('waiting', 'review')`, publicID, adminID, reason)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, r.missingOrDecided(ctx, publicID)
	}
	return r.Get(ctx, publicID)
}

func (r *CardPaymentRepository) missingOrDecided(ctx context.Context, publicID string) error {
	if _, err := r.Get(ctx, publicID); err != nil {
		return err
	}
	return domain.ErrCardPaymentDecided
}

func (r *CardPaymentRepository) AdminChats(ctx context.Context) ([]int64, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT b.chat_id FROM users u JOIN bot_users b ON b.user_id = u.id
		WHERE u.role = 'admin' AND b.blocked_at IS NULL`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
