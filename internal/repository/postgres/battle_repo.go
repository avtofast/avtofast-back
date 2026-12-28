package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type BattleRepository struct {
	db *DB
}

func NewBattleRepository(db *DB) *BattleRepository {
	return &BattleRepository{db: db}
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

const battleColumns = `b.id, b.public_id, b.kind, b.status, b.pack_id, b.question_ids, b.rematch_of,
	COALESCE((SELECT r.public_id FROM battles r WHERE r.rematch_of = b.id AND r.status <> 'cancelled'), ''),
	b.created_at, b.started_at, b.finished_at`

func scanBattle(row pgx.Row) (*domain.Battle, error) {
	var b domain.Battle
	err := row.Scan(&b.ID, &b.PublicID, &b.Kind, &b.Status, &b.PackID, &b.QuestionIDs, &b.RematchOf, &b.Rematch,
		&b.CreatedAt, &b.StartedAt, &b.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// firstName: rivals see no more of a learner than the first name. A guest has
// none.
const firstName = `CASE WHEN u.provider = 'guest' THEN '' ELSE LEFT(split_part(TRIM(u.display_name), ' ', 1), 24) END`

func loadPlayers(ctx context.Context, q querier, battles ...*domain.Battle) error {
	ids := make([]int64, len(battles))
	byID := make(map[int64]*domain.Battle, len(battles))
	for i, b := range battles {
		ids[i], byID[b.ID] = b.ID, b
	}
	rows, err := q.Query(ctx, `SELECT p.battle_id, p.id, p.user_id, `+firstName+`, p.replay_of, p.is_replay,
	                                  (SELECT o.finished_at FROM battle_players o WHERE o.id = p.replay_of),
	                                  p.marks, p.choices, p.times, p.seen_at, p.called_at, p.finished_at, p.has_left, p.outcome, p.points
	                           FROM battle_players p JOIN users u ON u.id = p.user_id
	                           WHERE p.battle_id = ANY($1) ORDER BY p.battle_id, p.seat`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var battleID int64
		var p domain.BattlePlayer
		if err := rows.Scan(&battleID, &p.ID, &p.UserID, &p.Name, &p.ReplayOf, &p.Replay, &p.PlayedAt, &p.Marks, &p.Choices, &p.Times,
			&p.SeenAt, &p.CalledAt, &p.FinishedAt, &p.Left, &p.Outcome, &p.Points); err != nil {
			return err
		}
		byID[battleID].Players = append(byID[battleID].Players, &p)
	}
	return rows.Err()
}

func insertPlayer(ctx context.Context, q querier, battleID int64, seat int, p *domain.BattlePlayer) error {
	return q.QueryRow(ctx, `INSERT INTO battle_players (battle_id, seat, user_id, replay_of, is_replay, marks, choices, times, seen_at, finished_at)
	                        VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
		battleID, seat, p.UserID, p.ReplayOf, p.Replay, p.Marks, orEmpty(p.Choices), orEmpty(p.Times), p.SeenAt, p.FinishedAt).Scan(&p.ID)
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (r *BattleRepository) Create(ctx context.Context, b *domain.Battle) (bool, error) {
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	err = tx.QueryRow(ctx, `INSERT INTO battles (public_id, kind, status, pack_id, question_ids, rematch_of, created_at, started_at)
	                        VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	                        ON CONFLICT (rematch_of) WHERE rematch_of IS NOT NULL AND status <> 'cancelled' DO NOTHING
	                        RETURNING id`,
		b.PublicID, b.Kind, b.Status, b.PackID, b.QuestionIDs, b.RematchOf, b.CreatedAt, b.StartedAt).Scan(&b.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for i, p := range b.Players {
		if err := insertPlayer(ctx, tx, b.ID, i+1, p); err != nil {
			return false, err
		}
	}
	return true, tx.Commit(ctx)
}

func (r *BattleRepository) Get(ctx context.Context, publicID string) (*domain.Battle, error) {
	b, err := scanBattle(r.db.Pool.QueryRow(ctx, `SELECT `+battleColumns+` FROM battles b WHERE b.public_id = $1`, publicID))
	if err != nil || b == nil {
		return nil, err
	}
	return b, loadPlayers(ctx, r.db.Pool, b)
}

func (r *BattleRepository) Change(ctx context.Context, publicID string, fn func(b *domain.Battle) (bool, error)) (*domain.Battle, error) {
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	b, err := scanBattle(tx.QueryRow(ctx, `SELECT `+battleColumns+` FROM battles b WHERE b.public_id = $1 FOR UPDATE OF b`, publicID))
	if err != nil || b == nil {
		return nil, err
	}
	if err := loadPlayers(ctx, tx, b); err != nil {
		return nil, err
	}
	changed, err := fn(b)
	if err != nil || !changed {
		return b, err
	}
	if _, err := tx.Exec(ctx, `UPDATE battles SET status = $2, started_at = $3, finished_at = $4 WHERE id = $1`,
		b.ID, b.Status, b.StartedAt, b.FinishedAt); err != nil {
		return nil, err
	}
	for i, p := range b.Players {
		if p.ID == 0 {
			if err := insertPlayer(ctx, tx, b.ID, i+1, p); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE battle_players SET marks = $2, choices = $3, times = $4, seen_at = GREATEST(seen_at, $5), called_at = $6,
		                               finished_at = $7, has_left = $8, outcome = $9, points = $10 WHERE id = $1`,
			p.ID, p.Marks, orEmpty(p.Choices), orEmpty(p.Times), p.SeenAt, p.CalledAt, p.FinishedAt, p.Left, p.Outcome, p.Points); err != nil {
			return nil, err
		}
	}
	return b, tx.Commit(ctx)
}

func (r *BattleRepository) Seen(ctx context.Context, playerID int64, now time.Time) error {
	_, err := r.db.Pool.Exec(ctx, `UPDATE battle_players SET seen_at = $2 WHERE id = $1`, playerID, now)
	return err
}

func (r *BattleRepository) JoinRandom(ctx context.Context, userID int64, packID string, now time.Time) (string, error) {
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// SKIP LOCKED: two who search at the same moment take different rivals.
	b, err := scanBattle(tx.QueryRow(ctx, `SELECT `+battleColumns+` FROM battles b
	                                       WHERE b.status = 'waiting' AND b.kind = 'random' AND b.pack_id = $2
	                                         AND EXISTS (SELECT 1 FROM battle_players p
	                                                     WHERE p.battle_id = b.id AND p.user_id <> $1 AND p.seen_at > $3)
	                                         AND NOT EXISTS (SELECT 1 FROM battle_players p WHERE p.battle_id = b.id AND p.user_id = $1)
	                                       ORDER BY b.created_at LIMIT 1 FOR UPDATE OF b SKIP LOCKED`,
		userID, packID, now.Add(-domain.BattleHere)))
	if err != nil || b == nil {
		return "", err
	}
	b.Start(now)
	if _, err := tx.Exec(ctx, `UPDATE battles SET status = $2, started_at = $3 WHERE id = $1`, b.ID, b.Status, b.StartedAt); err != nil {
		return "", err
	}
	if err := insertPlayer(ctx, tx, b.ID, 2, &domain.BattlePlayer{UserID: userID, SeenAt: &now}); err != nil {
		return "", err
	}
	return b.PublicID, tx.Commit(ctx)
}

func (r *BattleRepository) Current(ctx context.Context, userID int64) (string, error) {
	var id string
	err := r.db.Pool.QueryRow(ctx, `SELECT b.public_id FROM battle_players p JOIN battles b ON b.id = p.battle_id
	                                WHERE p.user_id = $1 AND NOT p.is_replay AND p.finished_at IS NULL AND b.status = 'playing'
	                                ORDER BY b.id DESC LIMIT 1`, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (r *BattleRepository) DropWaiting(ctx context.Context, userID int64) error {
	_, err := r.db.Pool.Exec(ctx, `UPDATE battles b SET status = 'cancelled'
	                               WHERE b.status = 'waiting' AND b.kind = 'random'
	                                 AND EXISTS (SELECT 1 FROM battle_players p WHERE p.battle_id = b.id AND p.user_id = $1)`, userID)
	return err
}

func (r *BattleRepository) Questions(ctx context.Context, packID string, count int) ([]string, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT q.public_id FROM questions q
	                                   WHERE q.pack_id = $1 AND q.status = 'published'
	                                     AND (SELECT COUNT(DISTINCT t.locale) FROM question_translations t
	                                          WHERE t.question_id = q.id AND t.prompt <> '' AND t.locale IN ($3, $4, $5)) = 3
	                                   ORDER BY RANDOM() LIMIT $2`,
		packID, count, domain.LocaleUzLatn, domain.LocaleUzCyrl, domain.LocaleRu)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (r *BattleRepository) Replay(ctx context.Context, userID int64, packID string, playerID int64) (*domain.Battle, *domain.BattlePlayer, error) {
	var publicID string
	// Of the latest games, so that the questions and the rivals change; not
	// one in which most questions were left to run out.
	err := r.db.Pool.QueryRow(ctx, `SELECT g.public_id, g.player_id FROM (
	                                    SELECT b.public_id, p.id AS player_id
	                                    FROM battle_players p JOIN battles b ON b.id = p.battle_id
	                                    WHERE b.status = 'finished' AND b.pack_id = $2 AND p.user_id <> $1 AND ($3 = 0 OR p.id = $3)
	                                      AND NOT p.is_replay AND NOT p.has_left
	                                      AND LENGTH(p.marks) = CARDINALITY(b.question_ids)
	                                      AND LENGTH(REPLACE(p.marks, '-', '')) >= 8
	                                      AND NOT EXISTS (SELECT 1 FROM battle_players m JOIN battles mb ON mb.id = m.battle_id
	                                                      WHERE m.user_id = $1 AND NOT m.is_replay AND mb.question_ids = b.question_ids)
	                                      AND (SELECT COUNT(*) FROM questions q WHERE q.public_id = ANY(b.question_ids) AND q.status = 'published')
	                                          = CARDINALITY(b.question_ids)
	                                    ORDER BY p.id DESC LIMIT 100) g
	                                ORDER BY RANDOM() LIMIT 1`, userID, packID, playerID).Scan(&publicID, &playerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	b, err := r.Get(ctx, publicID)
	if err != nil || b == nil {
		return nil, nil, err
	}
	for _, p := range b.Players {
		if p.ID == playerID {
			return b, p, nil
		}
	}
	return nil, nil, nil
}

func (r *BattleRepository) Stale(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT b.public_id FROM battles b
	                                   WHERE (b.status = 'waiting' AND (b.created_at < $1
	                                            OR (b.kind = 'random' AND NOT EXISTS (SELECT 1 FROM battle_players p WHERE p.battle_id = b.id AND p.seen_at > $2))))
	                                      OR (b.status = 'playing' AND b.started_at < $3
	                                            AND EXISTS (SELECT 1 FROM battle_players p WHERE p.battle_id = b.id
	                                                        AND NOT p.is_replay AND p.finished_at IS NULL AND p.seen_at < $3))
	                                   LIMIT 200`,
		now.Add(-domain.BattleInviteLife), now.Add(-domain.BattleHere), now.Add(-domain.BattleGone))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (r *BattleRepository) Credit(ctx context.Context, playerID int64) (bool, error) {
	tag, err := r.db.Pool.Exec(ctx, `UPDATE battle_players SET credited = TRUE WHERE id = $1 AND NOT credited AND NOT is_replay`, playerID)
	return tag.RowsAffected() == 1, err
}

func (r *BattleRepository) ScoredWith(ctx context.Context, userID, rivalID int64, since time.Time) (int, error) {
	var n int
	err := r.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM battle_players p
	                                JOIN battle_players o ON o.battle_id = p.battle_id AND o.id <> p.id
	                                WHERE p.user_id = $1 AND o.user_id = $2 AND p.points > 0 AND NOT o.is_replay AND p.finished_at >= $3`,
		userID, rivalID, since).Scan(&n)
	return n, err
}

func (r *BattleRepository) Stats(ctx context.Context, userID int64) (domain.BattleStats, error) {
	var s domain.BattleStats
	err := r.db.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(p.points), 0), COUNT(*) FILTER (WHERE p.outcome = 'win'), COUNT(*) FILTER (WHERE p.outcome <> 'solo')
	                                FROM battle_players p JOIN battles b ON b.id = p.battle_id
	                                WHERE p.user_id = $1 AND NOT p.is_replay AND b.status = 'finished'`, userID).Scan(&s.Points, &s.Wins, &s.Battles)
	return s, err
}

func (r *BattleRepository) Ranking(ctx context.Context, userID int64, since time.Time, limit int) ([]domain.BattleRank, *domain.BattleRank, error) {
	// With as many points, who had them first is ahead. Guests are not listed.
	rows, err := r.db.Pool.Query(ctx, `WITH period AS (
	                                       SELECT p.user_id, SUM(p.points) AS points, MAX(p.finished_at) AS at
	                                       FROM battle_players p WHERE p.points > 0 AND p.finished_at >= $2
	                                       GROUP BY p.user_id),
	                                   ranked AS (
	                                       SELECT ROW_NUMBER() OVER (ORDER BY s.points DESC, s.at, s.user_id) AS place, s.user_id, s.points, `+firstName+` AS name
	                                       FROM period s JOIN users u ON u.id = s.user_id WHERE u.provider <> 'guest')
	                                   SELECT place, user_id, points, name,
	                                          (SELECT COALESCE(SUM(a.points), 0) FROM battle_players a WHERE a.user_id = ranked.user_id)
	                                   FROM ranked WHERE place <= $3 OR user_id = $1 ORDER BY place`, userID, since, limit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	top := []domain.BattleRank{}
	var mine *domain.BattleRank
	for rows.Next() {
		var x domain.BattleRank
		if err := rows.Scan(&x.Place, &x.UserID, &x.Points, &x.Name, &x.Total); err != nil {
			return nil, nil, err
		}
		x.Me, x.Level = x.UserID == userID, domain.BattleLevel(x.Total)
		if x.Me {
			own := x
			mine = &own
		}
		if x.Place <= limit {
			top = append(top, x)
		}
	}
	return top, mine, rows.Err()
}

func (r *BattleRepository) History(ctx context.Context, userID int64, limit int) ([]*domain.Battle, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT `+battleColumns+` FROM battles b JOIN battle_players p ON p.battle_id = b.id
	                                   WHERE p.user_id = $1 AND NOT p.is_replay AND b.status = 'finished'
	                                   ORDER BY b.id DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*domain.Battle
	for rows.Next() {
		b, err := scanBattle(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, b)
	}
	if err := rows.Err(); err != nil || len(list) == 0 {
		return nil, err
	}
	return list, loadPlayers(ctx, r.db.Pool, list...)
}

func (r *BattleRepository) Chat(ctx context.Context, userID int64) (int64, string, string, error) {
	var chatID int64
	var locale, telegramLang string
	err := r.db.Pool.QueryRow(ctx, `SELECT b.chat_id, COALESCE(up.locale, ''), COALESCE(b.language_code, '')
	                                FROM bot_users b LEFT JOIN user_preferences up ON up.user_id = b.user_id
	                                WHERE b.user_id = $1 AND b.blocked_at IS NULL`, userID).Scan(&chatID, &locale, &telegramLang)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", "", nil
	}
	return chatID, locale, telegramLang, err
}
