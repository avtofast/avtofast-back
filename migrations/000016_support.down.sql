-- 000016_support.down.sql
DROP TABLE IF EXISTS support_copies;
DROP TABLE IF EXISTS support_questions;
ALTER TABLE bot_users DROP COLUMN IF EXISTS support_until;
