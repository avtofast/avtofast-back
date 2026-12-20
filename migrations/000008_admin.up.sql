-- 000008_admin.up.sql
-- What the admin panel manages: tariffs, and the one-time codes admins sign
-- in with (sent through the Telegram bot, so there are no admin passwords).

CREATE TABLE IF NOT EXISTS plans (
    id            BIGSERIAL PRIMARY KEY,
    code          VARCHAR(32) UNIQUE NOT NULL,
    title         VARCHAR(64) NOT NULL,
    description   TEXT NOT NULL DEFAULT '',
    duration_days INT NOT NULL CHECK (duration_days > 0),
    price_uzs     BIGINT NOT NULL CHECK (price_uzs >= 0),
    active        BOOLEAN NOT NULL DEFAULT TRUE,
    highlight     BOOLEAN NOT NULL DEFAULT FALSE,
    sort_order    INT NOT NULL DEFAULT 0,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- The launch tariffs. Seeded once; after that the admin panel owns them.
INSERT INTO plans (code, title, description, duration_days, price_uzs, highlight, sort_order) VALUES
    ('week',    'Haftalik', 'Imtihon oldidan tezkor takrorlash', 7,  49000,  FALSE, 1),
    ('month',   'Oylik',    'Noldan imtihongacha',               30, 119000, TRUE,  2),
    ('quarter', '3 oylik',  'Shoshilmasdan, puxta tayyorgarlik', 90, 319000, FALSE, 3)
ON CONFLICT (code) DO NOTHING;

CREATE TABLE IF NOT EXISTS admin_login_codes (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- SHA-256 of the code; the code itself is only ever in the Telegram message.
    code_hash  VARCHAR(64) NOT NULL,
    attempts   INT NOT NULL DEFAULT 0,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_admin_login_codes_user ON admin_login_codes(user_id, created_at DESC);

-- @username, so an admin can sign in with it.
ALTER TABLE bot_users ADD COLUMN IF NOT EXISTS username VARCHAR(64);
CREATE INDEX IF NOT EXISTS idx_bot_users_username ON bot_users(lower(username));

-- Which entitlement grants came from where (admin grant, Payme, Click).
ALTER TABLE purchases ADD COLUMN IF NOT EXISTS plan_id BIGINT REFERENCES plans(id);
ALTER TABLE purchases ADD COLUMN IF NOT EXISTS amount_uzs BIGINT NOT NULL DEFAULT 0;
