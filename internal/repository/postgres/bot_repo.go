package postgres

import (
	"context"

	"github.com/avtofast/avtofast-back/internal/domain"
)

// BotRepository keeps the Telegram bot's link to each learner and finds who
// is due a study reminder.
type BotRepository struct {
	db *DB
}

func NewBotRepository(db *DB) *BotRepository {
	return &BotRepository{db: db}
}

func (r *BotRepository) UpsertBotUser(ctx context.Context, u *domain.BotUser) error {
	// A learner who blocked the bot and pressed /start again is reachable
	// again. The first source a learner came from is kept.
	_, err := r.db.Pool.Exec(ctx, `INSERT INTO bot_users (telegram_id, user_id, chat_id, language_code, start_source, username, started_at, updated_at)
	                              VALUES ($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, ''), NOW(), NOW())
	                              ON CONFLICT (telegram_id) DO UPDATE SET
	                                  user_id = EXCLUDED.user_id,
	                                  chat_id = EXCLUDED.chat_id,
	                                  language_code = EXCLUDED.language_code,
	                                  username = EXCLUDED.username,
	                                  start_source = COALESCE(bot_users.start_source, EXCLUDED.start_source),
	                                  blocked_at = NULL,
	                                  updated_at = NOW()`,
		u.TelegramID, u.UserID, u.ChatID, u.LanguageCode, u.StartSource, u.Username)
	return err
}

func (r *BotRepository) MarkBlocked(ctx context.Context, telegramID int64) error {
	_, err := r.db.Pool.Exec(ctx, `UPDATE bot_users SET blocked_at = NOW(), updated_at = NOW() WHERE telegram_id = $1`, telegramID)
	return err
}

func (r *BotRepository) SetPhone(ctx context.Context, userID int64, phone string) error {
	_, err := r.db.Pool.Exec(ctx, `UPDATE users SET phone = $2, updated_at = NOW() WHERE id = $1`, userID, phone)
	return err
}

func (r *BotRepository) SetReminder(ctx context.Context, userID int64, on bool, hhmm string) error {
	_, err := r.db.Pool.Exec(ctx, `INSERT INTO notification_preferences (user_id, study_reminder, reminder_time, timezone, updated_at)
	                              VALUES ($1, $2, $3, 'Asia/Tashkent', NOW())
	                              ON CONFLICT (user_id) DO UPDATE SET
	                                  study_reminder = EXCLUDED.study_reminder,
	                                  reminder_time = CASE WHEN EXCLUDED.study_reminder THEN EXCLUDED.reminder_time ELSE notification_preferences.reminder_time END,
	                                  updated_at = NOW()`,
		userID, on, hhmm)
	return err
}

func (r *BotRepository) DueReminders(ctx context.Context, hhmm string, today string) ([]domain.ReminderTarget, error) {
	// Learners without a preferences row get the default 19:00 reminder.
	// "Studied today" is a practice answer on today's Tashkent date — the
	// pool runs in that zone, so ::date is local.
	const query = `SELECT b.user_id, b.chat_id, split_part(u.display_name, ' ', 1),
	                      (SELECT COUNT(*) FROM user_mistakes um WHERE um.user_id = b.user_id AND um.next_review_at <= NOW()),
	                      COALESCE(s.streak_days, 0),
	                      COALESCE(o.daily_question_goal, 10),
	                      EXISTS (SELECT 1 FROM user_diagnostics d WHERE d.user_id = b.user_id),
	                      COALESCE(up.locale, ''), COALESCE(b.language_code, '')
	               FROM bot_users b
	               LEFT JOIN user_preferences up ON up.user_id = b.user_id
	               JOIN users u ON u.id = b.user_id
	               LEFT JOIN notification_preferences np ON np.user_id = b.user_id
	               LEFT JOIN user_stats s ON s.user_id = b.user_id
	               LEFT JOIN user_onboardings o ON o.user_id = b.user_id
	               WHERE b.blocked_at IS NULL
	                 AND COALESCE(np.study_reminder, TRUE)
	                 AND COALESCE(np.reminder_time, '19:00') = $1
	                 AND (b.last_reminded_on IS NULL OR b.last_reminded_on < $2::date)
	                 AND NOT EXISTS (
	                     SELECT 1 FROM practice_session_questions psq
	                     JOIN practice_sessions ps ON ps.id = psq.session_id
	                     WHERE ps.user_id = b.user_id AND psq.answered_at::date = $2::date
	                 )`
	rows, err := r.db.Pool.Query(ctx, query, hhmm, today)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ReminderTarget
	for rows.Next() {
		var t domain.ReminderTarget
		if err := rows.Scan(&t.UserID, &t.ChatID, &t.FirstName, &t.DueMistakes, &t.StreakDays, &t.DailyGoal, &t.HasDiagnostic, &t.Locale, &t.TelegramLang); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *BotRepository) MarkReminded(ctx context.Context, userID int64, today string) error {
	_, err := r.db.Pool.Exec(ctx, `UPDATE bot_users SET last_reminded_on = $2::date, updated_at = NOW() WHERE user_id = $1`, userID, today)
	return err
}

func (r *BotRepository) PreferredLocale(ctx context.Context, userID int64) (string, error) {
	var locale string
	err := r.db.Pool.QueryRow(ctx, `SELECT locale FROM user_preferences WHERE user_id = $1`, userID).Scan(&locale)
	if err != nil {
		// No row: the learner never chose; the caller falls back to Telegram's.
		return "", nil
	}
	return locale, nil
}
