# Payment Gateway Wrapper — MCP Server Guide

This service ships with a built-in **Model Context Protocol (MCP)** server (JSON-RPC 2.0, `2024-11-05`) so any AI agent (Antigravity, Cursor, Claude Desktop, Windsurf, Copilot) can understand, query, and operate the Payment Gateway.

## Option 1: Streamable HTTP (Recommended — Zero Local Build)

The main HTTP server mounts the MCP endpoint directly at `/mcp`, authenticated using your `X-API-Key` (or `Authorization: Bearer <API_KEY>`).

Add to your IDE's `mcp.json` (see `mcp.example.json`):
```json
{
  "mcpServers": {
    "payment-gateway": {
      "url": "http://localhost:8080/mcp",
      "headers": {
        "X-API-Key": "your-api-key"
      }
    }
  }
}
```

## Option 2: Local Stdio Binary

```bash
go build -o bin/payment-mcp ./cmd/mcp
```
Configure your MCP client with env vars:
- `PAYMENT_GATEWAY_URL=http://localhost:8080`
- `PAYMENT_API_KEY=your-api-key`
- `WEBHOOK_SIGNING_SECRET=your-webhook-secret`

## Available MCP Tools
| Tool | Description |
| --- | --- |
| `check_health` | Check service health, DB connectivity, and enabled PSP providers |
| `create_payment` | Create a unified payment session with `Idempotency-Key` |
| `get_payment` | Fetch payment state (supports `sync: true`) |
| `refund_payment` | Trigger refund on a `SUCCEEDED` payment |
| `verify_downstream_signature` | Verify `X-Payment-Signature` HMAC-SHA256 headers |
| `get_integration_guide` | Return `AI_GUIDE.md` directly to the agent |

## Available MCP Resources
- `payment://guide/ai` — `AI_GUIDE.md`
- `payment://guide/mcp` — `MCP_GUIDE.md`
- `payment://schema/sql` — `migrations/001_init_payments_schema.sql`
