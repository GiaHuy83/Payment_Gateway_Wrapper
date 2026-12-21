-- ============================================================================
-- Migration 002: Dynamic PSP Provider Credentials (`payments.provider_configs`)
-- Allows configuring PayOS, VNPay, and Stripe keys via the Admin Console UI
-- without restarting the stateless service.
-- ============================================================================

CREATE TABLE IF NOT EXISTS payments.provider_configs (
    provider   TEXT PRIMARY KEY CHECK (provider IN ('payos', 'vnpay', 'stripe')),
    enabled    BOOLEAN NOT NULL DEFAULT FALSE,
    config     JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE payments.provider_configs ENABLE ROW LEVEL SECURITY;
