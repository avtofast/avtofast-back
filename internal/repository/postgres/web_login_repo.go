package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/jackc/pgx/v5"
)

type WebLoginRepository struct {
	db *DB
}

func NewWebLoginRepository(db *DB) *WebLoginRepository {
	return &WebLoginRepository{db: db}
}

func (r *WebLoginRepository) CreateLink(ctx context.Context, codeHash, userAgent string, expiresAt time.Time) error {
	// Expired links are swept as new ones come in.
	_, _ = r.db.Pool.Exec(ctx, `DELETE FROM web_login_links WHERE expires_at < NOW() - INTERVAL '1 day'`)
	_, err := r.db.Pool.Exec(ctx, `INSERT INTO web_login_links (code_hash, user_agent, expires_at) VALUES ($1, $2, $3)`,
		codeHash, userAgent, expiresAt)
	return err
}

func (r *WebLoginRepository) scan(row pgx.Row) (*domain.WebLoginLink, error) {
	var l domain.WebLoginLink
	err := row.Scan(&l.ID, &l.Status, &l.UserID, &l.UserAgent, &l.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &l, err
}

func (r *WebLoginRepository) LinkByHash(ctx context.Context, codeHash string) (*domain.WebLoginLink, error) {
	return r.scan(r.db.Pool.QueryRow(ctx, `SELECT id, status, user_id, user_agent, expires_at FROM web_login_links WHERE code_hash = $1`, codeHash))
}

func (r *WebLoginRepository) LinkByID(ctx context.Context, id int64) (*domain.WebLoginLink, error) {
	return r.scan(r.db.Pool.QueryRow(ctx, `SELECT id, status, user_id, user_agent, expires_at FROM web_login_links WHERE id = $1`, id))
}

func (r *WebLoginRepository) Decide(ctx context.Context, id int64, approve bool, userID int64) (bool, error) {
	status := domain.WebLoginRejected
	if approve {
		status = domain.WebLoginApproved
	}
	tag, err := r.db.Pool.Exec(ctx, `UPDATE web_login_links SET status = $2, user_id = $3, approved_at = NOW()
		WHERE id = $1 AND status = 'pending' AND expires_at > NOW()`, id, status, userID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (r *WebLoginRepository) Consume(ctx context.Context, codeHash string) (int64, bool, error) {
	var userID int64
	err := r.db.Pool.QueryRow(ctx, `UPDATE web_login_links SET status = 'consumed'
		WHERE code_hash = $1 AND status = 'approved' AND expires_at > NOW()
		RETURNING user_id`, codeHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return userID, err == nil, err
}
