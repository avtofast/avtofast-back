-- 000015_saved_questions.up.sql
-- The questions a learner has saved ("Saqlanganlar") to come back to. They
-- stay until the learner takes them off.
CREATE TABLE IF NOT EXISTS saved_questions (
    user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    question_id BIGINT NOT NULL REFERENCES questions(id) ON DELETE CASCADE,
    saved_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, question_id)
);
