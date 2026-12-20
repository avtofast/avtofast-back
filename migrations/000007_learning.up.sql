-- 000007_learning.up.sql
-- The learning engine's own records: the placement (diagnostic) test each
-- learner takes on joining, and the Telegram bot's link to each learner —
-- the chat it may write to with reminders.

CREATE TABLE IF NOT EXISTS user_diagnostics (
    id             BIGSERIAL PRIMARY KEY,
    user_id        BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- The practice session the test ran in; its answers are the evidence.
    session_id     BIGINT REFERENCES practice_sessions(id) ON DELETE SET NULL,
    correct_count  INT NOT NULL,
    question_count INT NOT NULL,
    -- Per-group scores and the plan derived from them, as shown to the learner.
    result         JSONB NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_user_diagnostics_user ON user_diagnostics(user_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_user_diagnostics_session ON user_diagnostics(session_id);

CREATE TABLE IF NOT EXISTS bot_users (
    telegram_id      BIGINT PRIMARY KEY,
    user_id          BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    chat_id          BIGINT NOT NULL,
    language_code    VARCHAR(16),
    -- The /start payload (t.me/bot?start=instagram): where the learner came from.
    start_source     VARCHAR(64),
    started_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Set when Telegram reports the bot blocked; no reminders after that.
    blocked_at       TIMESTAMPTZ,
    -- The Tashkent day the last reminder went out, so one goes out per day.
    last_reminded_on DATE,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_bot_users_user ON bot_users(user_id);

-- Mastery reads a learner's latest answers per topic.
CREATE INDEX IF NOT EXISTS idx_psq_answered ON practice_session_questions(session_id, answered_at)
    WHERE answered_at IS NOT NULL;
