package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/jackc/pgx/v5"
)

type SupportRepository struct {
	db *DB
}

func NewSupportRepository(db *DB) *SupportRepository {
	return &SupportRepository{db: db}
}

func (r *SupportRepository) Open(ctx context.Context, userID int64, until time.Time) error {
	_, err := r.db.Pool.Exec(ctx, `UPDATE bot_users SET support_until = $2 WHERE user_id = $1`, userID, until)
	return err
}

func (r *SupportRepository) Close(ctx context.Context, userID int64) error {
	_, err := r.db.Pool.Exec(ctx, `UPDATE bot_users SET support_until = NULL WHERE user_id = $1 AND support_until IS NOT NULL`, userID)
	return err
}

func (r *SupportRepository) IsOpen(ctx context.Context, userID int64) (bool, error) {
	var open bool
	err := r.db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bot_users WHERE user_id = $1 AND support_until > NOW())`, userID).Scan(&open)
	return open, err
}

func (r *SupportRepository) Ask(ctx context.Context, q *domain.SupportQuestion) (bool, error) {
	// The SELECT sees the table as it was before this INSERT.
	var more bool
	err := r.db.Pool.QueryRow(ctx, `INSERT INTO support_questions (user_id, chat_id, message_id) VALUES ($1, $2, $3)
	                               RETURNING id, EXISTS (SELECT 1 FROM support_questions
	                                   WHERE user_id = $1 AND created_at > NOW() - INTERVAL '1 minute')`,
		q.UserID, q.ChatID, q.MessageID).Scan(&q.ID, &more)
	return more, err
}

func (r *SupportRepository) AddCopy(ctx context.Context, questionID, chatID, messageID int64) error {
	_, err := r.db.Pool.Exec(ctx, `INSERT INTO support_copies (chat_id, message_id, question_id) VALUES ($1, $2, $3)
	                              ON CONFLICT (chat_id, message_id) DO UPDATE SET question_id = EXCLUDED.question_id`, chatID, messageID, questionID)
	return err
}

func (r *SupportRepository) ByCopy(ctx context.Context, chatID, messageID int64) (*domain.SupportQuestion, error) {
	var q domain.SupportQuestion
	err := r.db.Pool.QueryRow(ctx, `SELECT q.id, q.user_id, q.chat_id, q.message_id, COALESCE(up.locale, ''), COALESCE(b.language_code, '')
	                               FROM support_copies c
	                               JOIN support_questions q ON q.id = c.question_id
	                               LEFT JOIN user_preferences up ON up.user_id = q.user_id
	                               LEFT JOIN bot_users b ON b.user_id = q.user_id
	                               WHERE c.chat_id = $1 AND c.message_id = $2`, chatID, messageID).
		Scan(&q.ID, &q.UserID, &q.ChatID, &q.MessageID, &q.Locale, &q.TelegramLang)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &q, nil
}

func (r *SupportRepository) Answered(ctx context.Context, questionID, adminID int64) error {
	_, err := r.db.Pool.Exec(ctx, `UPDATE support_questions SET answered_at = NOW(), answered_by = $2 WHERE id = $1`, questionID, adminID)
	return err
}
