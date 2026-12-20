ALTER TABLE purchases DROP COLUMN IF EXISTS amount_uzs;
ALTER TABLE purchases DROP COLUMN IF EXISTS plan_id;
DROP INDEX IF EXISTS idx_bot_users_username;
ALTER TABLE bot_users DROP COLUMN IF EXISTS username;
DROP TABLE IF EXISTS admin_login_codes;
DROP TABLE IF EXISTS plans;
