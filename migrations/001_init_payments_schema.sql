-- ============================================================================
-- Payment Gateway Wrapper Service — Supabase PostgreSQL Schema Migration
-- ============================================================================
-- Designed to share the same Supabase PostgreSQL instance as Auth App while
-- keeping all payment ledger data isolated in a dedicated `payments` schema.
-- ============================================================================

CREATE SCHEMA IF NOT EXISTS payments;

-- Restrict default public/Supabase API roles from accessing the payments schema directly.
-- The backend service connects with the database/service role via DATABASE_URL.
REVOKE ALL ON SCHEMA payments FROM PUBLIC;

-- ----------------------------------------------------------------------------
-- 1. Payment Transactions Ledger + Idempotency
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS payments.transactions (
    id                 TEXT PRIMARY KEY,
    idempotency_key    TEXT NOT NULL UNIQUE,
    request_hash       TEXT NOT NULL,
    merchant_order_id  TEXT NOT NULL,
    provider           TEXT NOT NULL,
    provider_tx_id     TEXT,
    amount             BIGINT NOT NULL CHECK (amount > 0),
    currency           TEXT NOT NULL CHECK (char_length(currency) = 3),
    status             TEXT NOT NULL CHECK (
                           status IN (
                               'PENDING',
                               'PROCESSING',
                               'SUCCEEDED',
                               'FAILED',
                               'EXPIRED',
                               'REFUNDED'
                           )
                       ),
    description        TEXT NOT NULL DEFAULT '',
    checkout_url       TEXT NOT NULL DEFAULT '',
    qr_data            TEXT NOT NULL DEFAULT '',
    callback_url       TEXT NOT NULL DEFAULT '',
    return_url         TEXT NOT NULL DEFAULT '',
    cancel_url         TEXT NOT NULL DEFAULT '',
    metadata           JSONB NOT NULL DEFAULT '{}'::jsonb,
    failure_reason     TEXT NOT NULL DEFAULT '',
    expires_at         TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Lookup by provider + provider_tx_id (used on inbound webhooks & sync)
CREATE UNIQUE INDEX IF NOT EXISTS idx_payments_tx_provider_tx_id
    ON payments.transactions (provider, provider_tx_id)
    WHERE provider_tx_id IS NOT NULL AND provider_tx_id <> '';

-- Lookup by merchant order ID
CREATE INDEX IF NOT EXISTS idx_payments_tx_merchant_order_id
    ON payments.transactions (merchant_order_id);

-- Partial index for active/non-terminal transactions (reconciliation / expiry sweeps)
CREATE INDEX IF NOT EXISTS idx_payments_tx_active_status
    ON payments.transactions (status, created_at)
    WHERE status IN ('PENDING', 'PROCESSING');

-- ----------------------------------------------------------------------------
-- 2. Inbound PSP Webhook Deduplication & Audit Log
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS payments.webhook_events (
    id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    provider           TEXT NOT NULL,
    dedup_key          TEXT NOT NULL,
    provider_event_id  TEXT NOT NULL DEFAULT '',
    provider_tx_id     TEXT NOT NULL DEFAULT '',
    payment_id         TEXT REFERENCES payments.transactions (id) ON DELETE SET NULL,
    target_status      TEXT NOT NULL,
    raw_payload        TEXT NOT NULL,
    processed_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (provider, dedup_key)
);

CREATE INDEX IF NOT EXISTS idx_payments_webhook_events_payment_id
    ON payments.webhook_events (payment_id)
    WHERE payment_id IS NOT NULL;

-- ----------------------------------------------------------------------------
-- 3. Downstream Webhook Forwarding Audit Log
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS payments.webhook_deliveries (
    id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id           TEXT NOT NULL,
    payment_id         TEXT NOT NULL REFERENCES payments.transactions (id) ON DELETE CASCADE,
    callback_url       TEXT NOT NULL,
    status             TEXT NOT NULL CHECK (status IN ('PENDING', 'DELIVERED', 'FAILED')),
    attempt_count      INTEGER NOT NULL DEFAULT 0,
    last_http_status   INTEGER NOT NULL DEFAULT 0,
    last_error         TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_payments_webhook_deliveries_payment_id
    ON payments.webhook_deliveries (payment_id);

-- ----------------------------------------------------------------------------
-- 4. Security: Enable Row Level Security on all tables
-- ----------------------------------------------------------------------------
-- Blocks accidental access via Supabase PostgREST Data API (anon/authenticated).
-- Backend connects as the Postgres owner / service role which bypasses RLS.
ALTER TABLE payments.transactions       ENABLE ROW LEVEL SECURITY;
ALTER TABLE payments.webhook_events     ENABLE ROW LEVEL SECURITY;
ALTER TABLE payments.webhook_deliveries ENABLE ROW LEVEL SECURITY;
