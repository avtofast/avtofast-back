-- 000016_support.up.sql
-- Questions to the team through the bot ("Bizga yozish"). The messages
-- themselves stay at Telegram; here is only who asked and which message in
-- an admin's chat stands for the question, so that a reply to it finds its way.
ALTER TABLE bot_users ADD COLUMN IF NOT EXISTS support_until TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS support_questions (
    id          BIGSERIAL PRIMARY KEY,
    user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    chat_id     BIGINT NOT NULL,
    message_id  BIGINT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    answered_at TIMESTAMPTZ,
    answered_by BIGINT REFERENCES users(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_support_questions_user ON support_questions(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS support_copies (
    chat_id     BIGINT NOT NULL,
    message_id  BIGINT NOT NULL,
    question_id BIGINT NOT NULL REFERENCES support_questions(id) ON DELETE CASCADE,
    PRIMARY KEY (chat_id, message_id)
);
CREATE INDEX IF NOT EXISTS idx_support_copies_question ON support_copies(question_id);
