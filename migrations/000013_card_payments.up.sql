-- 000013_card_payments.up.sql
-- Premium bought by a transfer to our card, through the Telegram bot: the
-- learner picks a tariff, gets the card, sends the receipt, and an admin
-- confirms it in the panel. (000012 is the WLCM branch's.)

-- The card the bot hands out; at most one row, edited in the admin panel.
CREATE TABLE IF NOT EXISTS payment_card (
    id         INT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    number     VARCHAR(16) NOT NULL,
    holder     VARCHAR(64) NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- The price and the days are copied from the plan: editing a tariff must not
-- change what somebody was asked to pay.
CREATE TABLE IF NOT EXISTS card_payments (
    id             BIGSERIAL PRIMARY KEY,
    public_id      VARCHAR(64) UNIQUE NOT NULL,
    user_id        BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plan_id        BIGINT NOT NULL REFERENCES plans(id),
    plan_code      VARCHAR(32) NOT NULL,
    duration_days  INT NOT NULL CHECK (duration_days > 0),
    amount_uzs     BIGINT NOT NULL CHECK (amount_uzs > 0),
    status         VARCHAR(16) NOT NULL DEFAULT 'waiting', -- waiting (for the receipt) | review | approved | rejected
    -- The receipt stays at Telegram; this is the bot's handle to it.
    receipt_file   TEXT NOT NULL DEFAULT '',
    receipt_unique VARCHAR(64) NOT NULL DEFAULT '',
    receipt_mime   VARCHAR(64) NOT NULL DEFAULT '',
    receipt_at     TIMESTAMPTZ,
    reject_reason  TEXT NOT NULL DEFAULT '',
    decided_by     BIGINT REFERENCES users(id) ON DELETE SET NULL,
    decided_at     TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_card_payments_status ON card_payments(status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_card_payments_receipt ON card_payments(receipt_unique) WHERE receipt_unique <> '';
-- One request in progress per learner.
CREATE UNIQUE INDEX IF NOT EXISTS idx_card_payments_open ON card_payments(user_id) WHERE status IN ('waiting', 'review');
