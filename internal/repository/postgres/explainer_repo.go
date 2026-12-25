package postgres

import (
	"context"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/jackc/pgx/v5"
)

// ExplainerOpenRepository keeps which questions' explanations each learner has
// opened for free.
type ExplainerOpenRepository struct {
	db *DB
}

func NewExplainerOpenRepository(db *DB) *ExplainerOpenRepository {
	return &ExplainerOpenRepository{db: db}
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func explainerUse(ctx context.Context, q rowQuerier, userID int64, today time.Time) (use domain.ExplainerUse, err error) {
	err = q.QueryRow(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE opened_at >= $2) FROM explainer_opens WHERE user_id = $1`, userID, today).
		Scan(&use.Total, &use.Today)
	return use, err
}

func (r *ExplainerOpenRepository) ExplainerUse(ctx context.Context, userID int64, today time.Time) (domain.ExplainerUse, error) {
	return explainerUse(ctx, r.db.Pool, userID, today)
}

func (r *ExplainerOpenRepository) OpenedExplainers(ctx context.Context, userID int64, questionIDs []string) (map[string]bool, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT question_id FROM explainer_opens WHERE user_id = $1 AND question_id = ANY($2)`, userID, questionIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	open := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		open[id] = true
	}
	return open, rows.Err()
}

func (r *ExplainerOpenRepository) OpenExplainer(ctx context.Context, userID int64, questionID string, today time.Time) (bool, error) {
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// The learner's row is the lock: opens of one learner go one by one.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
		return false, err
	}
	var open bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM explainer_opens WHERE user_id = $1 AND question_id = $2)`, userID, questionID).Scan(&open); err != nil {
		return false, err
	}
	if open {
		return true, nil
	}
	use, err := explainerUse(ctx, tx, userID, today)
	if err != nil {
		return false, err
	}
	if domain.NewExplainerAccess(false, use).FreeLeft == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO explainer_opens (user_id, question_id) VALUES ($1, $2)`, userID, questionID); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}
