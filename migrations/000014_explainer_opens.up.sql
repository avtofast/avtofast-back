-- 000014_explainer_opens.up.sql
-- The questions whose audio or video explanation a learner has opened for
-- free. A question counts once and stays open for good.
CREATE TABLE IF NOT EXISTS explainer_opens (
    user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    question_id VARCHAR(64) NOT NULL, -- questions.public_id
    opened_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, question_id)
);
