-- 000011_first_choice.up.sql
-- The learner's first answer to a question in a session. Answering again
-- replaces selected_choice_id, and the trap set ("Qopqonli savollar") is built
-- from first answers only. Rows from before this column have NULL here: their
-- selected_choice_id is the only answer known.
ALTER TABLE practice_session_questions ADD COLUMN IF NOT EXISTS first_choice_id VARCHAR(16);
