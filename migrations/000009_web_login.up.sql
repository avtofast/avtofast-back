-- 000009_web_login.up.sql
-- Signing in from a web browser through Telegram: the browser asks for a
-- one-time link, the learner opens it in @avtofast_bot and confirms, and the
-- browser — polling — receives a session for that Telegram account.

CREATE TABLE IF NOT EXISTS web_login_links (
    id          BIGSERIAL PRIMARY KEY,
    -- SHA-256 of the secret in the link; the secret itself is only in the
    -- browser that asked for it and in the /start payload.
    code_hash   VARCHAR(64) UNIQUE NOT NULL,
    status      VARCHAR(16) NOT NULL DEFAULT 'pending', -- pending | approved | rejected | consumed
    user_id     BIGINT REFERENCES users(id) ON DELETE CASCADE,
    -- Shown in the bot so the learner can tell whose browser it is.
    user_agent  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at  TIMESTAMPTZ NOT NULL,
    approved_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_web_login_links_expires ON web_login_links(expires_at);
