package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/jackc/pgx/v5"
)

// AdminRepository serves the admin panel. Browser guests (provider "guest")
// are left out of every learner count and list: they are demo visits, not
// students.
type AdminRepository struct {
	db *DB
}

func NewAdminRepository(db *DB) *AdminRepository {
	return &AdminRepository{db: db}
}

var ErrNotFound = errors.New("not found")

// The pool runs in Asia/Tashkent, so CURRENT_DATE and ::date are local days.
func (r *AdminRepository) Stats(ctx context.Context) (*domain.AdminStats, error) {
	s := &domain.AdminStats{}
	err := r.db.Pool.QueryRow(ctx, `
		SELECT
		  (SELECT COUNT(*) FROM users WHERE provider <> 'guest'),
		  (SELECT COUNT(*) FROM users WHERE provider <> 'guest' AND created_at::date = CURRENT_DATE),
		  (SELECT COUNT(*) FROM users WHERE provider <> 'guest' AND created_at >= NOW() - INTERVAL '7 days'),
		  (SELECT COUNT(DISTINCT ps.user_id) FROM practice_session_questions psq JOIN practice_sessions ps ON ps.id = psq.session_id
		     WHERE psq.answered_at::date = CURRENT_DATE),
		  (SELECT COUNT(DISTINCT ps.user_id) FROM practice_session_questions psq JOIN practice_sessions ps ON ps.id = psq.session_id
		     WHERE psq.answered_at >= NOW() - INTERVAL '7 days'),
		  (SELECT COUNT(*) FROM practice_session_questions WHERE answered_at::date = CURRENT_DATE),
		  (SELECT COUNT(*) FROM user_diagnostics),
		  (SELECT COALESCE(AVG((result->>'passProbability')::float), 0) FROM user_diagnostics),
		  (SELECT COUNT(*) FROM mock_exams WHERE status = 'completed'),
		  (SELECT COUNT(*) FROM mock_exams WHERE status = 'completed' AND passed),
		  (SELECT COUNT(*) FROM entitlements WHERE tier = 'premium' AND status = 'active' AND (expires_at IS NULL OR expires_at > NOW())),
		  (SELECT COALESCE(SUM(amount_uzs), 0) FROM purchases WHERE verified_at >= NOW() - INTERVAL '30 days'),
		  (SELECT COALESCE(SUM(amount_uzs), 0) FROM purchases)`).Scan(
		&s.Users.Total, &s.Users.Today, &s.Users.Last7d,
		&s.Active.Today, &s.Active.Last7d, &s.AnswersToday,
		&s.Diagnostics.Total, &s.Diagnostics.AvgPassProbability,
		&s.MockExams.Total, &s.MockExams.Passed,
		&s.Subscriptions.Active, &s.Revenue.Last30d, &s.Revenue.Total,
	)
	if err != nil {
		return nil, err
	}
	s.Diagnostics.AvgPassProbability = float64(int(s.Diagnostics.AvgPassProbability*1000)) / 1000

	rows, err := r.db.Pool.Query(ctx, `
		WITH days AS (SELECT generate_series(CURRENT_DATE - 13, CURRENT_DATE, '1 day')::date AS day),
		     answers AS (
		       SELECT psq.answered_at::date AS day, ps.user_id
		       FROM practice_session_questions psq JOIN practice_sessions ps ON ps.id = psq.session_id
		       WHERE psq.answered_at >= CURRENT_DATE - 13)
		SELECT to_char(d.day, 'YYYY-MM-DD'),
		       (SELECT COUNT(*) FROM users u WHERE u.provider <> 'guest' AND u.created_at::date = d.day),
		       (SELECT COUNT(DISTINCT a.user_id) FROM answers a WHERE a.day = d.day),
		       (SELECT COUNT(*) FROM answers a WHERE a.day = d.day)
		FROM days d ORDER BY d.day`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d domain.AdminDay
		if err := rows.Scan(&d.Day, &d.Signups, &d.Active, &d.Answers); err != nil {
			return nil, err
		}
		s.Series = append(s.Series, d)
	}
	return s, rows.Err()
}

const adminUserSelect = `
	SELECT u.id, u.public_id, u.display_name, NULLIF(u.phone, ''), u.provider, u.provider_id, u.role, u.created_at,
	       la.last_active,
	       COALESCE(s.total_answered, 0), COALESCE(s.total_correct, 0),
	       d.pass,
	       COALESCE(e.tier, 'free'),
	       CASE WHEN e.tier = 'premium' THEN e.expires_at END
	FROM users u
	LEFT JOIN user_stats s ON s.user_id = u.id
	LEFT JOIN entitlements e ON e.user_id = u.id
	LEFT JOIN LATERAL (
	    SELECT MAX(psq.answered_at) AS last_active
	    FROM practice_sessions ps JOIN practice_session_questions psq ON psq.session_id = ps.id
	    WHERE ps.user_id = u.id) la ON TRUE
	LEFT JOIN LATERAL (
	    SELECT (result->>'passProbability')::float AS pass
	    FROM user_diagnostics WHERE user_id = u.id ORDER BY created_at DESC LIMIT 1) d ON TRUE`

func scanAdminUser(row pgx.Row) (*domain.AdminUser, error) {
	var u domain.AdminUser
	var providerID string
	var correct int
	if err := row.Scan(&u.InternalID, &u.ID, &u.DisplayName, &u.Phone, &u.Provider, &providerID, &u.Role, &u.CreatedAt,
		&u.LastActiveAt, &u.Answered, &correct, &u.PassProbability, &u.Subscription.Tier, &u.Subscription.ExpiresAt); err != nil {
		return nil, err
	}
	if u.Subscription.Tier == "premium" && u.Subscription.ExpiresAt != nil && u.Subscription.ExpiresAt.Before(time.Now()) {
		u.Subscription.Tier = "free"
	}
	if u.Answered > 0 {
		u.Accuracy = float64(int(float64(correct)/float64(u.Answered)*1000)) / 1000
	}
	if u.Provider == "telegram" {
		if id, err := strconv.ParseInt(strings.TrimPrefix(providerID, "tg_"), 10, 64); err == nil {
			u.TelegramID = &id
		}
	}
	return &u, nil
}

// userFilter: by name or phone (substring), or exact Telegram id.
const userFilter = `u.provider <> 'guest' AND ($1 = '' OR u.display_name ILIKE '%' || $1 || '%'
	OR regexp_replace(COALESCE(u.phone, ''), '\D', '', 'g') LIKE '%' || NULLIF(regexp_replace($1, '\D', '', 'g'), '') || '%'
	OR u.provider_id = 'tg_' || $1)`

func (r *AdminRepository) ListUsers(ctx context.Context, q string, limit, offset int) ([]domain.AdminUser, int, error) {
	q = strings.TrimSpace(q)
	var total int
	if err := r.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM users u WHERE `+userFilter, q).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.Pool.Query(ctx, adminUserSelect+` WHERE `+userFilter+` ORDER BY u.created_at DESC LIMIT $2 OFFSET $3`, q, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []domain.AdminUser{}
	for rows.Next() {
		u, err := scanAdminUser(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *u)
	}
	return out, total, rows.Err()
}

func (r *AdminRepository) GetUser(ctx context.Context, publicID string) (*domain.AdminUser, error) {
	u, err := scanAdminUser(r.db.Pool.QueryRow(ctx, adminUserSelect+` WHERE u.public_id = $1`, publicID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (r *AdminRepository) RecentSessions(ctx context.Context, userID int64, limit int) ([]domain.AdminSession, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT ps.public_id, ps.mode, ps.created_at, ps.total_questions,
		       COUNT(psq.answered_at), COUNT(*) FILTER (WHERE psq.is_correct)
		FROM practice_sessions ps
		LEFT JOIN practice_session_questions psq ON psq.session_id = ps.id
		WHERE ps.user_id = $1
		GROUP BY ps.id
		ORDER BY ps.created_at DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AdminSession{}
	for rows.Next() {
		var s domain.AdminSession
		if err := rows.Scan(&s.ID, &s.Mode, &s.CreatedAt, &s.Total, &s.Answered, &s.Correct); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *AdminRepository) MockExams(ctx context.Context, userID int64, limit int) ([]domain.AdminMockExam, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT public_id, started_at, correct_count, question_count, passed
		FROM mock_exams WHERE user_id = $1 AND status = 'completed'
		ORDER BY started_at DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AdminMockExam{}
	for rows.Next() {
		var m domain.AdminMockExam
		if err := rows.Scan(&m.ID, &m.StartedAt, &m.Correct, &m.Total, &m.Passed); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *AdminRepository) ListResults(ctx context.Context, kind string, limit, offset int) ([]domain.AdminResult, int, error) {
	var countQ, listQ string
	if kind == "diagnostic" {
		countQ = `SELECT COUNT(*) FROM user_diagnostics`
		listQ = `SELECT COALESCE(ps.public_id, 'diag_' || d.id), 'diagnostic', d.created_at, u.public_id, u.display_name,
		                d.correct_count, d.question_count, NULL::boolean, (d.result->>'passProbability')::float
		         FROM user_diagnostics d JOIN users u ON u.id = d.user_id
		         LEFT JOIN practice_sessions ps ON ps.id = d.session_id
		         ORDER BY d.created_at DESC LIMIT $1 OFFSET $2`
	} else {
		countQ = `SELECT COUNT(*) FROM mock_exams WHERE status = 'completed'`
		listQ = `SELECT me.public_id, 'mock', COALESCE(me.completed_at, me.started_at), u.public_id, u.display_name,
		                me.correct_count, me.question_count, me.passed, NULL::float
		         FROM mock_exams me JOIN users u ON u.id = me.user_id
		         WHERE me.status = 'completed'
		         ORDER BY COALESCE(me.completed_at, me.started_at) DESC LIMIT $1 OFFSET $2`
	}
	var total int
	if err := r.db.Pool.QueryRow(ctx, countQ).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.Pool.Query(ctx, listQ, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []domain.AdminResult{}
	for rows.Next() {
		var x domain.AdminResult
		if err := rows.Scan(&x.ID, &x.Type, &x.At, &x.User.ID, &x.User.DisplayName, &x.Correct, &x.Total, &x.Passed, &x.PassProbability); err != nil {
			return nil, 0, err
		}
		out = append(out, x)
	}
	return out, total, rows.Err()
}

// --- Questions ---

func (r *AdminRepository) TopicQuestionCounts(ctx context.Context, packID string) (map[string]int, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT category, COUNT(*) FROM questions WHERE pack_id = $1 AND status = 'published' GROUP BY category`, packID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var c string
		var n int
		if err := rows.Scan(&c, &n); err != nil {
			return nil, err
		}
		out[c] = n
	}
	return out, rows.Err()
}

// Attempts across practice and mock exams; error rate is wrong / attempts.
const adminQuestionSelect = `
	SELECT q.id, q.public_id, q.category, COALESCE(t.prompt, ''), q.image_url, COALESCE(t.choices, '[]'::jsonb),
	       q.correct_choice_id, COALESCE(t.explanation, ''), q.source_reference, q.status, q.updated_at,
	       COALESCE(st.attempts, 0), COALESCE(st.wrong, 0)
	FROM questions q
	LEFT JOIN question_translations t ON t.question_id = q.id AND t.locale = 'uz-Latn-UZ'
	LEFT JOIN (
	    SELECT question_id, COUNT(*) AS attempts, COUNT(*) FILTER (WHERE NOT is_correct) AS wrong
	    FROM (SELECT question_id, is_correct FROM practice_session_questions WHERE is_correct IS NOT NULL
	          UNION ALL
	          SELECT question_id, is_correct FROM mock_exam_questions WHERE is_correct IS NOT NULL) a
	    GROUP BY question_id) st ON st.question_id = q.id`

func scanAdminQuestion(row pgx.Row) (*domain.AdminQuestion, error) {
	var q domain.AdminQuestion
	var choicesRaw []byte
	var wrong int
	if err := row.Scan(&q.InternalID, &q.ID, &q.Category, &q.Prompt, &q.ImageURL, &choicesRaw, &q.CorrectChoiceID,
		&q.Explanation, &q.Reference, &q.Status, &q.UpdatedAt, &q.Attempts, &wrong); err != nil {
		return nil, err
	}
	var items []domain.ChoiceItem
	_ = json.Unmarshal(choicesRaw, &items)
	sortChoices(items)
	q.Choices = make([]domain.AdminChoice, 0, len(items))
	for _, c := range items {
		q.Choices = append(q.Choices, domain.AdminChoice{ID: c.ID, Text: c.Text})
	}
	if q.Attempts > 0 {
		q.ErrorRate = float64(int(float64(wrong)/float64(q.Attempts)*1000)) / 1000
	}
	if q.ImageURL != nil {
		p := domain.PublicMediaPath(*q.ImageURL)
		q.ImageURL = &p
	}
	return &q, nil
}

func sortChoices(items []domain.ChoiceItem) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].Position < items[j-1].Position; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

func (r *AdminRepository) ListQuestions(ctx context.Context, packID, q, category, sort string, limit, offset int) ([]domain.AdminQuestion, int, error) {
	where := ` WHERE q.pack_id = $1 AND ($2 = '' OR q.category = $2)
	           AND ($3 = '' OR t.prompt ILIKE '%' || $3 || '%' OR q.public_id = $3)`
	var total int
	if err := r.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM questions q
		LEFT JOIN question_translations t ON t.question_id = q.id AND t.locale = 'uz-Latn-UZ'`+where,
		packID, category, strings.TrimSpace(q)).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := ` ORDER BY q.updated_at DESC, q.id DESC`
	if sort == "hardest" {
		// Only questions with enough answers to judge; the rest after them.
		order = ` ORDER BY CASE WHEN COALESCE(st.attempts, 0) >= 20 THEN st.wrong::float / st.attempts ELSE -1 END DESC, q.id`
	}
	rows, err := r.db.Pool.Query(ctx, adminQuestionSelect+where+order+` LIMIT $4 OFFSET $5`,
		packID, category, strings.TrimSpace(q), limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []domain.AdminQuestion{}
	for rows.Next() {
		item, err := scanAdminQuestion(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *item)
	}
	return out, total, rows.Err()
}

func (r *AdminRepository) GetQuestion(ctx context.Context, publicID string) (*domain.AdminQuestion, error) {
	q, err := scanAdminQuestion(r.db.Pool.QueryRow(ctx, adminQuestionSelect+` WHERE q.public_id = $1`, publicID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return q, err
}

func draftChoices(d domain.QuestionDraft) ([]byte, string) {
	items := make([]domain.ChoiceItem, len(d.Choices))
	for i, text := range d.Choices {
		items[i] = domain.ChoiceItem{ID: string(rune('a' + i)), Text: text, Position: i + 1}
	}
	b, _ := json.Marshal(items)
	return b, items[d.CorrectIndex].ID
}

func (r *AdminRepository) CreateQuestion(ctx context.Context, packID, publicID string, d domain.QuestionDraft) error {
	choices, correct := draftChoices(d)
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var qid int64
	err = tx.QueryRow(ctx, `
		INSERT INTO questions (public_id, pack_table_id, pack_id, content_version, category, image_url, source_reference, correct_choice_id, status)
		SELECT $1, p.id, p.pack_id, p.version, $3, NULLIF($4, ''), $5, $6, 'published'
		FROM question_packs p WHERE p.pack_id = $2
		RETURNING id`, publicID, packID, d.Category, ptrOrEmpty(d.ImageURL), d.Reference, correct).Scan(&qid)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("pack %q not found", packID)
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO question_translations (question_id, locale, prompt, choices, explanation)
		VALUES ($1, 'uz-Latn-UZ', $2, $3, $4)`, qid, d.Prompt, choices, d.Explanation); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *AdminRepository) UpdateQuestion(ctx context.Context, publicID string, d domain.QuestionDraft) error {
	choices, correct := draftChoices(d)
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var qid int64
	err = tx.QueryRow(ctx, `UPDATE questions SET category = $2, image_url = NULLIF($3, ''), source_reference = $4,
		correct_choice_id = $5, updated_at = NOW() WHERE public_id = $1 RETURNING id`,
		publicID, d.Category, ptrOrEmpty(d.ImageURL), d.Reference, correct).Scan(&qid)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO question_translations (question_id, locale, prompt, choices, explanation)
		VALUES ($1, 'uz-Latn-UZ', $2, $3, $4)
		ON CONFLICT (question_id, locale) DO UPDATE SET prompt = EXCLUDED.prompt, choices = EXCLUDED.choices,
		    explanation = EXCLUDED.explanation, updated_at = NOW()`, qid, d.Prompt, choices, d.Explanation); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func ptrOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (r *AdminRepository) SetQuestionStatus(ctx context.Context, publicID, status string) error {
	tag, err := r.db.Pool.Exec(ctx, `UPDATE questions SET status = $2, updated_at = NOW() WHERE public_id = $1`, publicID, status)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Plans ---

const planColumns = `id, code, title, description, duration_days, price_uzs, active, highlight, sort_order`

func scanPlan(row pgx.Row) (*domain.Plan, error) {
	var p domain.Plan
	err := row.Scan(&p.ID, &p.Code, &p.Title, &p.Description, &p.DurationDays, &p.PriceUZS, &p.Active, &p.Highlight, &p.SortOrder)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &p, err
}

func (r *AdminRepository) ListPlans(ctx context.Context, activeOnly bool) ([]domain.Plan, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT `+planColumns+` FROM plans WHERE (NOT $1 OR active) ORDER BY sort_order, id`, activeOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Plan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (r *AdminRepository) GetPlan(ctx context.Context, id int64) (*domain.Plan, error) {
	return scanPlan(r.db.Pool.QueryRow(ctx, `SELECT `+planColumns+` FROM plans WHERE id = $1`, id))
}

var ErrDuplicateCode = errors.New("a plan with this code already exists")

func (r *AdminRepository) CreatePlan(ctx context.Context, p *domain.Plan) error {
	err := r.db.Pool.QueryRow(ctx, `INSERT INTO plans (code, title, description, duration_days, price_uzs, active, highlight, sort_order)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		p.Code, p.Title, p.Description, p.DurationDays, p.PriceUZS, p.Active, p.Highlight, p.SortOrder).Scan(&p.ID)
	if err != nil && strings.Contains(err.Error(), "duplicate key") {
		return ErrDuplicateCode
	}
	return err
}

func (r *AdminRepository) UpdatePlan(ctx context.Context, id int64, pt domain.PlanPatch) (*domain.Plan, error) {
	p, err := scanPlan(r.db.Pool.QueryRow(ctx, `UPDATE plans SET
		code = COALESCE($2, code), title = COALESCE($3, title), description = COALESCE($4, description),
		duration_days = COALESCE($5, duration_days), price_uzs = COALESCE($6, price_uzs), active = COALESCE($7, active),
		highlight = COALESCE($8, highlight), sort_order = COALESCE($9, sort_order), updated_at = NOW()
		WHERE id = $1 RETURNING `+planColumns,
		id, pt.Code, pt.Title, pt.Description, pt.DurationDays, pt.PriceUZS, pt.Active, pt.Highlight, pt.SortOrder))
	if err != nil && strings.Contains(err.Error(), "duplicate key") {
		return nil, ErrDuplicateCode
	}
	return p, err
}

// --- Subscriptions ---

func (r *AdminRepository) GrantPremium(ctx context.Context, userID int64, days int, planID *int64, source, note string) (*domain.AdminSubscription, error) {
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Extend from the current expiry if it is still ahead, else from now.
	var expires time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO entitlements (user_id, tier, status, product_id, expires_at, features, updated_at)
		VALUES ($1, 'premium', 'active', $3, NOW() + make_interval(days => $2), '{}'::jsonb, NOW())
		ON CONFLICT (user_id) DO UPDATE SET
		    tier = 'premium', status = 'active', product_id = EXCLUDED.product_id,
		    expires_at = GREATEST(COALESCE(entitlements.expires_at, NOW()), NOW()) + make_interval(days => $2),
		    updated_at = NOW()
		RETURNING expires_at`, userID, days, source).Scan(&expires)
	if err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(map[string]any{"days": days, "note": note})
	if _, err := tx.Exec(ctx, `INSERT INTO purchases (public_id, user_id, platform, transaction_id, product_id, raw_payload, plan_id, amount_uzs)
		VALUES ($1, $2, 'admin', $1, $3, $4, $5, 0)`,
		fmt.Sprintf("grant_%d_%d", userID, time.Now().UnixNano()), userID, source, string(payload), planID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &domain.AdminSubscription{Tier: "premium", ExpiresAt: &expires}, nil
}

// --- Admin sign-in ---

var digitsOnly = regexp.MustCompile(`\D`)

func (r *AdminRepository) FindAdminByLogin(ctx context.Context, login string) (*domain.AdminLoginTarget, error) {
	login = strings.TrimSpace(login)
	base := `SELECT u.id, u.public_id, u.display_name, u.role, b.chat_id
	         FROM users u JOIN bot_users b ON b.user_id = u.id
	         WHERE u.role IN ('admin', 'content_publisher') AND b.blocked_at IS NULL AND `
	var row pgx.Row
	switch {
	case strings.HasPrefix(login, "@"):
		row = r.db.Pool.QueryRow(ctx, base+`lower(b.username) = lower($1)`, strings.TrimPrefix(login, "@"))
	case strings.HasPrefix(login, "+") || len(digitsOnly.ReplaceAllString(login, "")) >= 12:
		row = r.db.Pool.QueryRow(ctx, base+`regexp_replace(COALESCE(u.phone, ''), '\D', '', 'g') = $1`, digitsOnly.ReplaceAllString(login, ""))
	default:
		row = r.db.Pool.QueryRow(ctx, base+`b.telegram_id::text = $1`, digitsOnly.ReplaceAllString(login, ""))
	}
	var t domain.AdminLoginTarget
	err := row.Scan(&t.UserID, &t.PublicID, &t.DisplayName, &t.Role, &t.ChatID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &t, err
}

func (r *AdminRepository) SaveLoginCode(ctx context.Context, userID int64, codeHash string, expiresAt time.Time) error {
	// A new code replaces any older one still live.
	if _, err := r.db.Pool.Exec(ctx, `UPDATE admin_login_codes SET used_at = NOW() WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return err
	}
	_, err := r.db.Pool.Exec(ctx, `INSERT INTO admin_login_codes (user_id, code_hash, expires_at) VALUES ($1, $2, $3)`, userID, codeHash, expiresAt)
	return err
}

func (r *AdminRepository) CheckLoginCode(ctx context.Context, userID int64, codeHash string, maxAttempts int) (bool, error) {
	var id int64
	var hash string
	err := r.db.Pool.QueryRow(ctx, `SELECT id, code_hash FROM admin_login_codes
		WHERE user_id = $1 AND used_at IS NULL AND expires_at > NOW() AND attempts < $2
		ORDER BY created_at DESC LIMIT 1`, userID, maxAttempts).Scan(&id, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if hash != codeHash {
		_, err := r.db.Pool.Exec(ctx, `UPDATE admin_login_codes SET attempts = attempts + 1 WHERE id = $1`, id)
		return false, err
	}
	_, err = r.db.Pool.Exec(ctx, `UPDATE admin_login_codes SET used_at = NOW() WHERE id = $1`, id)
	return err == nil, err
}

func (r *AdminRepository) SetRole(ctx context.Context, userID int64, role string) error {
	_, err := r.db.Pool.Exec(ctx, `UPDATE users SET role = $2, updated_at = NOW() WHERE id = $1`, userID, role)
	return err
}
