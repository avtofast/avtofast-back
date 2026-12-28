-- 000018_battles.up.sql
-- "Bellashuv": two learners answer the same ten questions at the same time.
-- question_ids are the questions' public ids, in the order they are asked.
CREATE TABLE IF NOT EXISTS battles (
    id           BIGSERIAL PRIMARY KEY,
    public_id    VARCHAR(64) NOT NULL UNIQUE,
    kind         VARCHAR(16) NOT NULL, -- random, friend, replay, solo
    status       VARCHAR(16) NOT NULL, -- waiting, playing, finished, cancelled
    pack_id      VARCHAR(64) NOT NULL,
    question_ids TEXT[] NOT NULL,
    rematch_of   BIGINT REFERENCES battles(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at   TIMESTAMPTZ,
    finished_at  TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_battles_open ON battles(status, created_at) WHERE status IN ('waiting', 'playing');
CREATE UNIQUE INDEX IF NOT EXISTS idx_battles_rematch ON battles(rematch_of) WHERE rematch_of IS NOT NULL AND status <> 'cancelled';

-- One row for each side. marks has a character for each question answered:
-- 1 right, 0 wrong, - out of time; choices and times (ms) go with it.
-- replay_of is the finished game whose answers this side repeats: its player
-- is not here and gets no points.
CREATE TABLE IF NOT EXISTS battle_players (
    id          BIGSERIAL PRIMARY KEY,
    battle_id   BIGINT NOT NULL REFERENCES battles(id) ON DELETE CASCADE,
    seat        SMALLINT NOT NULL,
    user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    replay_of   BIGINT REFERENCES battle_players(id) ON DELETE SET NULL,
    is_replay   BOOLEAN NOT NULL DEFAULT FALSE,
    marks       VARCHAR(32) NOT NULL DEFAULT '',
    choices     TEXT[] NOT NULL DEFAULT '{}',
    times       INT[] NOT NULL DEFAULT '{}',
    seen_at     TIMESTAMPTZ,
    called_at   TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    has_left    BOOLEAN NOT NULL DEFAULT FALSE,
    outcome     VARCHAR(8) NOT NULL DEFAULT '', -- win, lose, draw, solo
    points      INT NOT NULL DEFAULT 0,
    credited    BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (battle_id, seat)
);
CREATE INDEX IF NOT EXISTS idx_battle_players_user ON battle_players(user_id, battle_id DESC);
CREATE INDEX IF NOT EXISTS idx_battle_players_points ON battle_players(finished_at) WHERE points > 0;
