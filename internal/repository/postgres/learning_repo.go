package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/jackc/pgx/v5"
)

// LearningRepository reads the evidence the learning model is built from —
// a learner's answers — and keeps placement test results.
type LearningRepository struct {
	db *DB
}

func NewLearningRepository(db *DB) *LearningRepository {
	return &LearningRepository{db: db}
}

func (r *LearningRepository) TopicAnswers(ctx context.Context, userID int64, window int) ([]domain.TopicAnswers, error) {
	// Practice and mock exam answers alike; only each topic's latest window.
	const query = `WITH answers AS (
	                   SELECT q.category, psq.is_correct AS correct, psq.answered_at
	                   FROM practice_session_questions psq
	                   JOIN practice_sessions ps ON ps.id = psq.session_id
	                   JOIN questions q ON q.id = psq.question_id
	                   WHERE ps.user_id = $1 AND psq.answered_at IS NOT NULL AND psq.is_correct IS NOT NULL
	                   UNION ALL
	                   -- "Bilmayman" in a finished placement test is a known gap,
	                   -- not a missing answer: it counts as wrong.
	                   SELECT q.category, FALSE, ps.completed_at
	                   FROM practice_session_questions psq
	                   JOIN practice_sessions ps ON ps.id = psq.session_id
	                   JOIN questions q ON q.id = psq.question_id
	                   WHERE ps.user_id = $1 AND ps.mode = 'diagnostic' AND ps.status = 'completed'
	                     AND psq.answered_at IS NULL
	                   UNION ALL
	                   SELECT q.category, meq.is_correct, meq.answered_at
	                   FROM mock_exam_questions meq
	                   JOIN mock_exams me ON me.id = meq.exam_id
	                   JOIN questions q ON q.id = meq.question_id
	                   WHERE me.user_id = $1 AND meq.answered_at IS NOT NULL AND meq.is_correct IS NOT NULL
	               ), ranked AS (
	                   SELECT category, correct,
	                          ROW_NUMBER() OVER (PARTITION BY category ORDER BY answered_at DESC) AS rn
	                   FROM answers
	               )
	               SELECT category, COUNT(*), COUNT(*) FILTER (WHERE correct)
	               FROM ranked WHERE rn <= $2
	               GROUP BY category`
	rows, err := r.db.Pool.Query(ctx, query, userID, window)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.TopicAnswers
	for rows.Next() {
		var t domain.TopicAnswers
		if err := rows.Scan(&t.Category, &t.Answered, &t.Correct); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *LearningRepository) GroupExamWeights(ctx context.Context, packID string) (map[string]float64, error) {
	const query = `SELECT q.category, COUNT(*)
	               FROM ticket_questions tq
	               JOIN tickets t ON t.id = tq.ticket_id
	               JOIN questions q ON q.id = tq.question_id
	               WHERE t.pack_id = $1
	               GROUP BY q.category`
	rows, err := r.db.Pool.Query(ctx, query, packID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]float64{}
	total := 0.0
	for rows.Next() {
		var category string
		var n int
		if err := rows.Scan(&category, &n); err != nil {
			return nil, err
		}
		topic, ok := domain.TopicByKey(category)
		if !ok {
			continue
		}
		counts[topic.Group] += float64(n)
		total += float64(n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if total > 0 {
		for k := range counts {
			counts[k] /= total
		}
	}
	return counts, nil
}

func (r *LearningRepository) SessionAnswers(ctx context.Context, sessionID int64) ([]domain.SessionAnswer, error) {
	const query = `SELECT q.id, q.category, psq.answered_at IS NOT NULL, COALESCE(psq.is_correct, FALSE)
	               FROM practice_session_questions psq
	               JOIN questions q ON q.id = psq.question_id
	               WHERE psq.session_id = $1
	               ORDER BY psq.order_index`
	rows, err := r.db.Pool.Query(ctx, query, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SessionAnswer
	for rows.Next() {
		var a domain.SessionAnswer
		if err := rows.Scan(&a.QuestionID, &a.Category, &a.Answered, &a.Correct); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *LearningRepository) SaveDiagnostic(ctx context.Context, userID, sessionID int64, d *domain.DiagnosticSummary) error {
	payload, err := json.Marshal(d)
	if err != nil {
		return err
	}
	// One result per session: completing twice keeps the first.
	_, err = r.db.Pool.Exec(ctx, `INSERT INTO user_diagnostics (user_id, session_id, correct_count, question_count, result, created_at)
	                              VALUES ($1, $2, $3, $4, $5, $6)
	                              ON CONFLICT (session_id) DO NOTHING`,
		userID, sessionID, d.Correct, d.Total, payload, d.CompletedAt)
	return err
}

func (r *LearningRepository) LatestDiagnostic(ctx context.Context, userID int64) (*domain.DiagnosticSummary, error) {
	var payload []byte
	err := r.db.Pool.QueryRow(ctx, `SELECT result FROM user_diagnostics WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1`, userID).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var d domain.DiagnosticSummary
	if err := json.Unmarshal(payload, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

func (r *LearningRepository) RecentlyCorrect(ctx context.Context, userID int64, since time.Time) (map[int64]bool, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT DISTINCT psq.question_id
	                                   FROM practice_session_questions psq
	                                   JOIN practice_sessions ps ON ps.id = psq.session_id
	                                   WHERE ps.user_id = $1 AND psq.is_correct AND psq.answered_at >= $2
	                                   UNION
	                                   SELECT meq.question_id
	                                   FROM mock_exam_questions meq
	                                   JOIN mock_exams me ON me.id = meq.exam_id
	                                   WHERE me.user_id = $1 AND meq.is_correct AND meq.answered_at >= $2`, userID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (r *LearningRepository) FirstAnswers(ctx context.Context, packID string) ([]domain.FirstAnswers, error) {
	// Ordered by when the session began, not by answered_at, which moves when
	// a question is answered again. Judged against today's answer key, so a
	// corrected question is not held against the learners who had it right.
	const query = `WITH answers AS (
	                   SELECT ps.user_id, psq.question_id, ps.created_at AS began,
	                          COALESCE(psq.first_choice_id, psq.selected_choice_id) AS choice
	                   FROM practice_session_questions psq
	                   JOIN practice_sessions ps ON ps.id = psq.session_id
	                   WHERE psq.selected_choice_id IS NOT NULL
	                   UNION ALL
	                   SELECT me.user_id, meq.question_id, me.started_at, meq.selected_choice_id
	                   FROM mock_exam_questions meq
	                   JOIN mock_exams me ON me.id = meq.exam_id
	                   WHERE meq.selected_choice_id IS NOT NULL
	               ), firsts AS (
	                   SELECT DISTINCT ON (user_id, question_id) question_id, choice
	                   FROM answers
	                   ORDER BY user_id, question_id, began
	               )
	               SELECT q.id, q.public_id, COUNT(*), COUNT(*) FILTER (WHERE f.choice <> q.correct_choice_id)
	               FROM firsts f
	               JOIN questions q ON q.id = f.question_id
	               WHERE q.pack_id = $1 AND q.status = 'published'
	               GROUP BY q.id, q.public_id`
	rows, err := r.db.Pool.Query(ctx, query, packID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.FirstAnswers
	for rows.Next() {
		var f domain.FirstAnswers
		if err := rows.Scan(&f.QuestionID, &f.PublicID, &f.Learners, &f.Wrong); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (r *LearningRepository) QuestionRecords(ctx context.Context, userID int64, packID string) ([]domain.QuestionRecord, error) {
	const query = `WITH answers AS (
	                   SELECT psq.question_id, psq.is_correct AS correct, psq.answered_at AS at, psq.id
	                   FROM practice_session_questions psq
	                   JOIN practice_sessions ps ON ps.id = psq.session_id
	                   WHERE ps.user_id = $1 AND psq.answered_at IS NOT NULL AND psq.is_correct IS NOT NULL
	                   UNION ALL
	                   -- "Bilmayman" in a finished placement test counts as
	                   -- wrong, as it does in TopicAnswers.
	                   SELECT psq.question_id, FALSE, ps.completed_at, psq.id
	                   FROM practice_session_questions psq
	                   JOIN practice_sessions ps ON ps.id = psq.session_id
	                   WHERE ps.user_id = $1 AND ps.mode = 'diagnostic' AND ps.status = 'completed'
	                     AND psq.answered_at IS NULL
	                   UNION ALL
	                   SELECT meq.question_id, meq.is_correct, meq.answered_at, meq.id
	                   FROM mock_exam_questions meq
	                   JOIN mock_exams me ON me.id = meq.exam_id
	                   WHERE me.user_id = $1 AND meq.answered_at IS NOT NULL AND meq.is_correct IS NOT NULL
	               ), ranked AS (
	                   SELECT question_id, correct, at,
	                          ROW_NUMBER() OVER (PARTITION BY question_id ORDER BY at DESC, id DESC) AS rn
	                   FROM answers
	               ), latest AS (
	                   SELECT question_id, COUNT(*) AS answers, MAX(at) AS at,
	                          BOOL_OR(correct) FILTER (WHERE rn = 1) AS last,
	                          BOOL_OR(correct) FILTER (WHERE rn = 2) AS previous
	                   FROM ranked
	                   GROUP BY question_id
	               )
	               SELECT q.id, q.public_id, q.category, COALESCE(l.answers, 0),
	                      COALESCE(l.last, FALSE), COALESCE(l.previous, FALSE), l.at
	               FROM questions q
	               LEFT JOIN latest l ON l.question_id = q.id
	               WHERE q.pack_id = $2 AND q.status = 'published'
	               ORDER BY q.id`
	rows, err := r.db.Pool.Query(ctx, query, userID, packID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.QuestionRecord
	for rows.Next() {
		var q domain.QuestionRecord
		var at *time.Time
		if err := rows.Scan(&q.QuestionID, &q.PublicID, &q.Category, &q.Answers, &q.Last, &q.Previous, &at); err != nil {
			return nil, err
		}
		if at != nil {
			q.LastAt = *at
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func (r *LearningRepository) SaveQuestion(ctx context.Context, userID int64, questionID string) (bool, error) {
	// The update keeps the time it was first saved and still counts the row,
	// so a question saved already is not taken for a missing one.
	tag, err := r.db.Pool.Exec(ctx, `INSERT INTO saved_questions (user_id, question_id)
	                                 SELECT $1, id FROM questions WHERE public_id = $2 AND status = 'published'
	                                 ON CONFLICT (user_id, question_id) DO UPDATE SET saved_at = saved_questions.saved_at`, userID, questionID)
	return tag.RowsAffected() > 0, err
}

func (r *LearningRepository) UnsaveQuestion(ctx context.Context, userID int64, questionID string) error {
	_, err := r.db.Pool.Exec(ctx, `DELETE FROM saved_questions s USING questions q
	                               WHERE s.user_id = $1 AND q.id = s.question_id AND q.public_id = $2`, userID, questionID)
	return err
}

func (r *LearningRepository) SavedQuestions(ctx context.Context, userID int64) (map[int64]time.Time, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT question_id, saved_at FROM saved_questions WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var id int64
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}
