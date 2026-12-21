# Payment Gateway Wrapper — AI Agent Integration Guide

This guide is designed for AI coding agents integrating external apps with the **Payment Gateway Wrapper Service**.

## 1. Overview & Authentication
- **Base URL**: Configured via `APP_URL` (e.g. `https://your-payment-gateway.onrender.com` or `http://localhost:8080`).
- **Internal API Auth**: Send `X-API-Key: <API_KEY>` on all `/api/v1/payments*` endpoints.
- **Database Isolation**: Shares the same Supabase PostgreSQL instance as `Auth App`, isolated inside the `payments` schema (`payments.transactions`, `payments.webhook_events`, `payments.webhook_deliveries`) with Row Level Security enabled.

## 2. Supported Providers
- `payos` — PayOS v2 (Vietnam VietQR / Bank Transfer, HMAC-SHA256)
- `vnpay` — VNPay v2.1.0 (Vietnam Payment Gateway, HMAC-SHA512)
- `stripe` — Stripe Checkout Sessions (Global Cards, `Stripe-Signature` HMAC-SHA256)

## 3. Core Endpoints

### Create Payment (`POST /api/v1/payments`)
Required headers:
- `X-API-Key: <API_KEY>`
- `Idempotency-Key: <unique-uuid-or-order-attempt-key>` (prevents double-charging on retries; reusing the same key with a different payload returns `409 Conflict`)

Request body:
```json
{
  "provider": "vnpay",
  "merchant_order_id": "ORD-2026-001",
  "amount": 150000,
  "currency": "VND",
  "description": "Pro Subscription",
  "callback_url": "https://your-app.example.com/webhooks/payment",
  "return_url": "https://your-app.example.com/checkout/success",
  "cancel_url": "https://your-app.example.com/checkout/cancel",
  "metadata": { "user_id": "usr_123" }
}
```
Response (`201 Created`, or `200 OK` with `Idempotent-Replayed: true`):
```json
{
  "id": "pay_...",
  "provider": "vnpay",
  "provider_tx_id": "...",
  "status": "PENDING",
  "amount": 150000,
  "currency": "VND",
  "checkout_url": "https://...",
  "qr_data": "..."
}
```

### Get Payment Status (`GET /api/v1/payments/{id}`)
- Add `?sync=true` to actively poll the upstream PSP when the payment is still `PENDING` or `PROCESSING`.

### Refund Payment (`POST /api/v1/payments/{id}/refund`)
- Only allowed when status is `SUCCEEDED` (`SUCCEEDED -> REFUNDED`).

### Inbound PSP Webhooks (`POST /api/v1/webhooks/{provider}`)
- Public endpoint (no `X-API-Key`).
- Verifies PSP cryptographic signature over the **exact raw request body bytes** and deduplicates via `provider_event_id` or `(provider, provider_tx_id, status)`.

## 4. State Machine
```text
PENDING    -> PROCESSING | SUCCEEDED | FAILED | EXPIRED
PROCESSING -> SUCCEEDED  | FAILED    | EXPIRED
SUCCEEDED  -> REFUNDED
FAILED     -> (terminal)
EXPIRED    -> (terminal)
REFUNDED   -> (terminal)
```
Out-of-order webhooks attempting forbidden transitions (e.g. `SUCCEEDED -> FAILED`) are rejected with `409 Conflict`.

## 5. Verifying Downstream Webhooks (`callback_url`)
Every state transition triggers an asynchronous POST to `callback_url` with exponential backoff retry:
- Header: `X-Payment-Signature: t=<unix_timestamp>,v1=<hex_hmac_sha256>`
- Signed payload: `"<unix_timestamp>." + rawBody` using `WEBHOOK_SIGNING_SECRET`.

### Node.js / TypeScript Verification Snippet
```ts
import crypto from "crypto";

export function verifyPaymentWebhook(rawBody: string, header: string, secret: string): boolean {
  const parts = Object.fromEntries(header.split(",").map((kv) => kv.split("=")));
  if (!parts.t || !parts.v1) return false;
  const expected = crypto
    .createHmac("sha256", secret)
    .update(`${parts.t}.${rawBody}`)
    .digest("hex");
  return crypto.timingSafeEqual(Buffer.from(parts.v1), Buffer.from(expected));
}
```
