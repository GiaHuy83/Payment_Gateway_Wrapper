# Payment Gateway Wrapper Service

Standalone, stateless **Payment Gateway Wrapper Service** written in **Go 1.22** (matching `Auth App`'s exact stack: Go standard `net/http`, `database/sql` + `github.com/lib/pq`, Alpine Docker image, and shared **Supabase PostgreSQL** isolated in its own `payments` schema).

## Architecture (Hexagonal + Strategy/Factory)

```text
cmd/
  server/main.go                   # 12-factor stateless HTTP + Streamable MCP entrypoint
  mcp/main.go                      # Local stdio MCP server binary for IDE agents
migrations/
  001_init_payments_schema.sql     # Isolated `payments` schema for shared Supabase Postgres
AI_GUIDE.md                        # AI Agent integration specification
MCP_GUIDE.md                       # MCP setup guide (Streamable HTTP /mcp + stdio)
mcp.example.json                   # Ready-to-use MCP client config
internal/
  config/config.go                 # Strict env-var configuration (zero hardcoded URLs/secrets)
  domain/
    models.go                      # Payment ledger & unified request/response models
    status.go                      # Controlled State Machine (PENDING -> ... -> REFUNDED)
    ports.go                       # PaymentProvider, PaymentRepository, WebhookForwarder ports
    errors.go                      # Typed domain sentinel errors
  service/
    payment_service.go             # Strict Idempotency, State Machine, Webhook & Sync orchestration
  adapter/
    http/server.go                 # REST API (X-API-Key auth, raw-body preservation on webhooks)
    mcp/server.go                  # MCP JSON-RPC 2.0 server (Streamable HTTP + stdio)
    provider/
      registry.go                  # ProviderRegistry (Factory)
      payos/payos.go               # PayOS v2 adapter (Vietnam QR / Bank Transfer, HMAC-SHA256)
      vnpay/vnpay.go               # VNPay v2.1.0 adapter (HMAC-SHA512)
      stripe/stripe.go             # Stripe Checkout adapter (Stripe-Signature HMAC-SHA256 + replay window)
    storage/
      postgres/store.go            # Supabase Postgres repository (explicit `payments.*` schema + FOR UPDATE)
      memory/store.go              # In-memory repository for unit tests
    forwarder/forwarder.go         # Async downstream HMAC-SHA256 webhook forwarder with exponential backoff
```

## Sharing Supabase PostgreSQL with `Auth App`

Both `Auth App` and `Payment Gateway` can point `DATABASE_URL` to the **exact same Supabase PostgreSQL instance**:
- `Auth App` tables live in `public.*`.
- `Payment Gateway` tables live in `payments.*` (`payments.transactions`, `payments.webhook_events`, `payments.webhook_deliveries`), configurable via `DB_SCHEMA`.
- Every SQL query explicitly qualifies `payments.<table>`, so it works reliably with Supabase's direct connection (port `5432`) and Transaction Pooler (port `6543`).
- Row Level Security (`ENABLE ROW LEVEL SECURITY`) is enabled on all tables and `REVOKE ALL ON SCHEMA payments FROM PUBLIC` blocks accidental Supabase PostgREST exposure.

## Unified REST API

| Method | Endpoint | Auth | Description |
| --- | --- | --- | --- |
| `GET` | `/health` | Public | Health check (DB ping + active providers) |
| `POST` | `/api/v1/payments` | `X-API-Key` + `Idempotency-Key` | Create payment session (`201 Created`, or `200 OK` with `Idempotent-Replayed: true` on safe retry, `409 Conflict` on payload mismatch) |
| `GET` | `/api/v1/payments/{id}` | `X-API-Key` | Get unified status (`?sync=true` polls upstream PSP) |
| `POST` | `/api/v1/payments/{id}/refund` | `X-API-Key` | Refund a `SUCCEEDED` payment |
| `POST` | `/api/v1/webhooks/{provider}` | PSP Cryptographic Signature | Raw-body IPN/Webhook receiver (`payos`, `vnpay`, `stripe`) |
| `GET`/`POST` | `/mcp` | `X-API-Key` or `Bearer` | Streamable HTTP MCP server for AI agents |

## State Machine

```text
PENDING    ──► PROCESSING | SUCCEEDED | FAILED | EXPIRED
PROCESSING ──► SUCCEEDED  | FAILED    | EXPIRED
SUCCEEDED  ──► REFUNDED
FAILED     ──► (terminal)
EXPIRED    ──► (terminal)
REFUNDED   ──► (terminal)
```

Out-of-order webhooks (e.g. `SUCCEEDED -> FAILED` or `SUCCEEDED -> PENDING`) are rejected with `409 Conflict`.

## Downstream Webhook Signing

When a payment transitions state, the service asynchronously POSTs a standardized JSON payload to `callback_url` with:
- Header: `X-Payment-Signature: t=<unix_timestamp>,v1=<hex_hmac_sha256>`
- Signed message: `<unix_timestamp>.<raw_json_body>` using `WEBHOOK_SIGNING_SECRET`.
- Retried with exponential backoff (`WEBHOOK_MAX_RETRIES`, `WEBHOOK_BASE_DELAY_MS`).

## Running Locally & Tests

```bash
cp .env.example .env
go test -v ./...
go run ./cmd/server
```

Or via Docker:
```bash
docker build -t payment-gateway .
docker run --env-file .env -p 8080:8080 payment-gateway
```
