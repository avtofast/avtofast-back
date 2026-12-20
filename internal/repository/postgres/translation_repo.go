package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/jackc/pgx/v5"
)

// TranslationRepository reads the official (Uzbek) bank for translation and
// keeps the translations with their review state.
type TranslationRepository struct {
	db *DB
}

func NewTranslationRepository(db *DB) *TranslationRepository {
	return &TranslationRepository{db: db}
}

func decodeChoices(raw []byte) []domain.ChoiceItem {
	var items []domain.ChoiceItem
	_ = json.Unmarshal(raw, &items)
	sortChoices(items)
	return items
}

func (r *TranslationRepository) Untranslated(ctx context.Context, packID, locale string, limit int) ([]domain.TranslationSource, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT q.id, q.public_id, q.category, uz.prompt, uz.choices, uz.explanation
		FROM questions q
		JOIN question_translations uz ON uz.question_id = q.id AND uz.locale = 'uz-Latn-UZ'
		LEFT JOIN question_translations t ON t.question_id = q.id AND t.locale = $2
		WHERE q.pack_id = $1 AND q.status = 'published' AND t.id IS NULL
		ORDER BY q.id
		LIMIT $3`, packID, locale, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.TranslationSource
	for rows.Next() {
		var s domain.TranslationSource
		var raw []byte
		if err := rows.Scan(&s.QuestionID, &s.PublicID, &s.Category, &s.Text.Prompt, &raw, &s.Text.Explanation); err != nil {
			return nil, err
		}
		for _, c := range decodeChoices(raw) {
			s.ChoiceIDs = append(s.ChoiceIDs, c.ID)
			s.Text.Choices = append(s.Text.Choices, c.Text)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *TranslationRepository) SaveTranslation(ctx context.Context, questionID int64, locale string, t domain.TranslationText, choiceIDs []string, status string, reviewerID *int64) error {
	if len(t.Choices) != len(choiceIDs) {
		return errors.New("translation must keep the number of choices")
	}
	items := make([]domain.ChoiceItem, len(choiceIDs))
	for i, id := range choiceIDs {
		items[i] = domain.ChoiceItem{ID: id, Text: strings.TrimSpace(t.Choices[i]), Position: i + 1}
	}
	choices, _ := json.Marshal(items)
	_, err := r.db.Pool.Exec(ctx, `
		INSERT INTO question_translations (question_id, locale, prompt, choices, explanation, review_status, reviewed_by, reviewed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, CASE WHEN $7::bigint IS NULL THEN NULL ELSE NOW() END)
		ON CONFLICT (question_id, locale) DO UPDATE SET
		    prompt = EXCLUDED.prompt, choices = EXCLUDED.choices, explanation = EXCLUDED.explanation,
		    review_status = EXCLUDED.review_status, reviewed_by = EXCLUDED.reviewed_by,
		    reviewed_at = EXCLUDED.reviewed_at, updated_at = NOW()`,
		questionID, locale, strings.TrimSpace(t.Prompt), choices, strings.TrimSpace(t.Explanation), status, reviewerID)
	return err
}

func (r *TranslationRepository) Progress(ctx context.Context, packID, locale string) (*domain.TranslationProgress, error) {
	var p domain.TranslationProgress
	err := r.db.Pool.QueryRow(ctx, `
		SELECT COUNT(*),
		       COUNT(*) FILTER (WHERE t.id IS NULL),
		       COUNT(*) FILTER (WHERE t.review_status = 'official'),
		       COUNT(*) FILTER (WHERE t.review_status = 'machine'),
		       COUNT(*) FILTER (WHERE t.review_status = 'approved')
		FROM questions q
		LEFT JOIN question_translations t ON t.question_id = q.id AND t.locale = $2
		WHERE q.pack_id = $1 AND q.status = 'published'`, packID, locale).Scan(&p.Total, &p.Missing, &p.Official, &p.Machine, &p.Approved)
	return &p, err
}

const reviewSelect = `
	SELECT q.public_id, q.category, q.image_url, q.correct_choice_id,
	       uz.prompt, uz.choices, uz.explanation,
	       t.review_status, t.prompt, t.choices, t.explanation
	FROM questions q
	JOIN question_translations uz ON uz.question_id = q.id AND uz.locale = 'uz-Latn-UZ'
	LEFT JOIN question_translations t ON t.question_id = q.id AND t.locale = $1`

func scanReview(row pgx.Row) (*domain.TranslationReviewItem, error) {
	var it domain.TranslationReviewItem
	var uzChoices []byte
	var status, prompt, explanation *string
	var tChoices []byte
	if err := row.Scan(&it.QuestionID, &it.Category, &it.ImageURL, &it.CorrectChoiceID,
		&it.Source.Prompt, &uzChoices, &it.Source.Explanation, &status, &prompt, &tChoices, &explanation); err != nil {
		return nil, err
	}
	for _, c := range decodeChoices(uzChoices) {
		it.Source.Choices = append(it.Source.Choices, domain.ReviewChoice{ID: c.ID, Text: c.Text})
	}
	it.Status = domain.TranslationMissing
	if status != nil {
		it.Status = *status
		target := domain.ReviewSide{Prompt: deref(prompt), Explanation: deref(explanation)}
		for _, c := range decodeChoices(tChoices) {
			target.Choices = append(target.Choices, domain.ReviewChoice{ID: c.ID, Text: c.Text})
		}
		it.Target = &target
	}
	if it.ImageURL != nil {
		p := domain.PublicMediaPath(*it.ImageURL)
		it.ImageURL = &p
	}
	return &it, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (r *TranslationRepository) ListForReview(ctx context.Context, packID, locale, status, q string, limit, offset int) ([]domain.TranslationReviewItem, int, error) {
	where := ` WHERE q.pack_id = $2 AND q.status = 'published'
	           AND ($3 = '' OR ($3 = 'missing' AND t.id IS NULL) OR t.review_status = $3)
	           AND ($4 = '' OR uz.prompt ILIKE '%' || $4 || '%' OR t.prompt ILIKE '%' || $4 || '%' OR q.public_id = $4)`
	q = strings.TrimSpace(q)
	var total int
	if err := r.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM questions q
		JOIN question_translations uz ON uz.question_id = q.id AND uz.locale = 'uz-Latn-UZ'
		LEFT JOIN question_translations t ON t.question_id = q.id AND t.locale = $1`+where,
		locale, packID, status, q).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.Pool.Query(ctx, reviewSelect+where+` ORDER BY q.id LIMIT $5 OFFSET $6`, locale, packID, status, q, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []domain.TranslationReviewItem{}
	for rows.Next() {
		it, err := scanReview(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *it)
	}
	return out, total, rows.Err()
}

func (r *TranslationRepository) ReviewItem(ctx context.Context, publicID, locale string) (*domain.TranslationReviewItem, error) {
	it, err := scanReview(r.db.Pool.QueryRow(ctx, reviewSelect+` WHERE q.public_id = $2`, locale, publicID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return it, err
}

// QuestionIDByPublicID resolves a bank question for a translation edit.
func (r *TranslationRepository) QuestionIDByPublicID(ctx context.Context, publicID string) (int64, []string, error) {
	var id int64
	var raw []byte
	err := r.db.Pool.QueryRow(ctx, `SELECT q.id, uz.choices FROM questions q
		JOIN question_translations uz ON uz.question_id = q.id AND uz.locale = 'uz-Latn-UZ'
		WHERE q.public_id = $1`, publicID).Scan(&id, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, ErrNotFound
	}
	var ids []string
	for _, c := range decodeChoices(raw) {
		ids = append(ids, c.ID)
	}
	return id, ids, err
}

// BankQuestion is a question of the bank as an importer of official
// translations needs it: its Uzbek choices and correct answer, and which
// review state each locale's translation is in.
type BankQuestion struct {
	ID              int64
	CorrectChoiceID string
	Prompt          string
	Explanation     string
	Choices         []domain.ChoiceItem
	Status          map[string]string // locale → review_status
}

// Bank loads every question of the pack, keyed by public id.
func (r *TranslationRepository) Bank(ctx context.Context, packID string) (map[string]*BankQuestion, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT q.public_id, q.id, q.correct_choice_id, uz.prompt, uz.explanation, uz.choices
		FROM questions q
		JOIN question_translations uz ON uz.question_id = q.id AND uz.locale = 'uz-Latn-UZ'
		WHERE q.pack_id = $1`, packID)
	if err != nil {
		return nil, err
	}
	out := map[string]*BankQuestion{}
	byID := map[int64]*BankQuestion{}
	for rows.Next() {
		var publicID string
		var raw []byte
		b := &BankQuestion{Status: map[string]string{}}
		if err := rows.Scan(&publicID, &b.ID, &b.CorrectChoiceID, &b.Prompt, &b.Explanation, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		b.Choices = decodeChoices(raw)
		out[publicID] = b
		byID[b.ID] = b
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	st, err := r.db.Pool.Query(ctx, `
		SELECT t.question_id, t.locale, t.review_status
		FROM question_translations t JOIN questions q ON q.id = t.question_id
		WHERE q.pack_id = $1 AND t.locale <> 'uz-Latn-UZ'`, packID)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	for st.Next() {
		var qid int64
		var locale, status string
		if err := st.Scan(&qid, &locale, &status); err != nil {
			return nil, err
		}
		if b := byID[qid]; b != nil {
			b.Status[locale] = status
		}
	}
	return out, st.Err()
}
