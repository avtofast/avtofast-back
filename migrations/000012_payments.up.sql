-- 000012_payments.up.sql
-- One row per attempt to buy Premium through WLCM (Payme, Click, Uzum). The
-- price and the days are copied from the plan: editing a tariff must not
-- change what somebody has already paid for.
CREATE TABLE IF NOT EXISTS payments (
    id              BIGSERIAL PRIMARY KEY,
    -- Our id for the payment; WLCM knows it as external_id.
    public_id       VARCHAR(64) UNIQUE NOT NULL,
    user_id         BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plan_id         BIGINT NOT NULL REFERENCES plans(id),
    plan_code       VARCHAR(32) NOT NULL,
    duration_days   INT NOT NULL CHECK (duration_days > 0),
    amount_uzs      BIGINT NOT NULL CHECK (amount_uzs > 0),
    provider        VARCHAR(16) NOT NULL, -- payme | click | uzum
    status          VARCHAR(16) NOT NULL DEFAULT 'pending', -- pending | paid | cancelled | refunded
    wlcm_order_id   BIGINT,
    -- The WLCM payment that last changed the status.
    wlcm_payment_id BIGINT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    paid_at         TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_payments_user ON payments(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_payments_pending ON payments(created_at) WHERE status = 'pending';
