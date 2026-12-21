package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"payment-gateway/internal/adapter/forwarder"
)

const protocolVersion = "2024-11-05"

// Config configures the MCP server's connection to the Payment Gateway Wrapper Service.
type Config struct {
	BaseURL              string
	APIKey               string
	APIKeys              []string // Optional full list of valid keys for Streamable HTTP auth
	WebhookSigningSecret string
	GuidePath            string
	MCPGuidePath         string
	SchemaPath           string
}

// Server implements a Model Context Protocol (MCP) JSON-RPC 2.0 server over both
// Streamable HTTP (/mcp) and stdio (cmd/mcp) so other AI agents can inspect, integrate,
// and operate the Payment Gateway Wrapper Service.
type Server struct {
	cfg        Config
	httpClient *http.Client
}

// NewServer creates an MCP Server targeting cfg.BaseURL.
func NewServer(cfg Config, httpClient *http.Client) *Server {
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.BaseURL == "" {
		cfg.BaseURL = "http://127.0.0.1:8080"
	}
	if cfg.GuidePath == "" {
		cfg.GuidePath = "AI_GUIDE.md"
	}
	if cfg.MCPGuidePath == "" {
		cfg.MCPGuidePath = "MCP_GUIDE.md"
	}
	if cfg.SchemaPath == "" {
		cfg.SchemaPath = "migrations/001_init_payments_schema.sql"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &Server{
		cfg:        cfg,
		httpClient: httpClient,
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// NewInProcessClient returns an *http.Client that dispatches requests directly
// to an in-process http.Handler (zero network overhead on Docker/Render).
func NewInProcessClient(handler http.Handler) *http.Client {
	return &http.Client{
		Transport: inProcessRoundTripper{handler: handler},
	}
}

type inProcessRoundTripper struct {
	handler http.Handler
}

func (rt inProcessRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := &inMemResponseWriter{
		header: make(http.Header),
		code:   http.StatusOK,
	}
	r2 := req.Clone(req.Context())
	r2.RequestURI = req.URL.RequestURI()
	rt.handler.ServeHTTP(rec, r2)
	return &http.Response{
		StatusCode: rec.code,
		Status:     fmt.Sprintf("%d %s", rec.code, http.StatusText(rec.code)),
		Header:     rec.header,
		Body:       io.NopCloser(bytes.NewReader(rec.body.Bytes())),
		Request:    req,
	}, nil
}

type inMemResponseWriter struct {
	header http.Header
	body   bytes.Buffer
	code   int
}

func (w *inMemResponseWriter) Header() http.Header         { return w.header }
func (w *inMemResponseWriter) WriteHeader(statusCode int)  { w.code = statusCode }
func (w *inMemResponseWriter) Write(b []byte) (int, error) { return w.body.Write(b) }

func (s *Server) validToken(provided string) bool {
	if provided == "" {
		return false
	}
	candidates := s.cfg.APIKeys
	if len(candidates) == 0 && s.cfg.APIKey != "" {
		candidates = []string{s.cfg.APIKey}
	}
	if len(candidates) == 0 {
		return true
	}
	pb := []byte(provided)
	for _, k := range candidates {
		if subtle.ConstantTimeCompare(pb, []byte(k)) == 1 {
			return true
		}
	}
	return false
}

// ServeHTTP exposes the MCP server over Streamable HTTP transport (GET/POST /mcp).
// Authenticates via X-API-Key or Authorization: Bearer <api-key>.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.Header.Get("X-API-Key"))
	if token == "" {
		auth := r.Header.Get("Authorization")
		if strings.HasPrefix(auth, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		}
	}
	if !s.validToken(token) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
		return
	}

	if r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":            "payment-gateway-mcp",
			"protocolVersion": protocolVersion,
			"transport":       "streamable-http",
			"endpoint":        s.cfg.BaseURL + "/mcp",
		})
		return
	}

	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req rpcRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
		})
		return
	}

	// JSON-RPC notification (no id): acknowledge with 202 Accepted.
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	resp := s.HandleRequest(r.Context(), req)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// ServeStdio runs the newline-delimited JSON-RPC 2.0 loop over stdin/stdout.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(out)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		resp := s.HandleRequest(ctx, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// HandleRequest dispatches a single MCP JSON-RPC 2.0 request.
func (s *Server) HandleRequest(ctx context.Context, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities": map[string]any{
					"tools":     map[string]any{},
					"resources": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "payment-gateway-mcp",
					"version": "1.0.0",
				},
			},
		}
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": toolDefinitions()}}
	case "tools/call":
		return s.handleToolCall(ctx, req)
	case "resources/list":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"resources": resourceDefinitions()}}
	case "resources/read":
		return s.handleResourceRead(req)
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}
	}
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "check_health",
			"description": "Check Payment Gateway Wrapper health, database connectivity, and list active PSP providers (payos, vnpay, stripe).",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "create_payment",
			"description": "Create a unified payment session with a registered PSP (payos, vnpay, stripe). Enforces strict Idempotency-Key.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"idempotency_key":   map[string]any{"type": "string", "description": "Unique client retry key (required)"},
					"provider":          map[string]any{"type": "string", "description": "PSP name: payos | vnpay | stripe"},
					"merchant_order_id": map[string]any{"type": "string", "description": "Caller's internal order ID"},
					"amount":            map[string]any{"type": "integer", "description": "Amount in minor units (e.g. VND dong or USD cents)"},
					"currency":          map[string]any{"type": "string", "description": "3-letter ISO-4217 currency code (VND, USD)"},
					"description":       map[string]any{"type": "string", "description": "Payment description"},
					"callback_url":      map[string]any{"type": "string", "description": "Downstream HTTPS webhook URL to receive signed payment status updates"},
					"return_url":        map[string]any{"type": "string", "description": "Browser redirect URL after checkout"},
					"cancel_url":        map[string]any{"type": "string", "description": "Browser redirect URL on cancel"},
				},
				"required": []string{"idempotency_key", "provider", "merchant_order_id", "amount", "currency"},
			},
		},
		{
			"name":        "get_payment",
			"description": "Fetch a payment's current unified status by ID. Set sync=true to actively poll the upstream PSP.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"payment_id": map[string]any{"type": "string", "description": "Internal payment ID (pay_...)"},
					"sync":       map[string]any{"type": "boolean", "description": "Poll upstream PSP if not in terminal state"},
				},
				"required": []string{"payment_id"},
			},
		},
		{
			"name":        "refund_payment",
			"description": "Refund a SUCCEEDED payment via the underlying PSP adapter.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"payment_id": map[string]any{"type": "string", "description": "Internal payment ID (pay_...)"},
					"amount":     map[string]any{"type": "integer", "description": "Optional refund amount in minor units (0 = full refund)"},
					"reason":     map[string]any{"type": "string", "description": "Refund reason"},
				},
				"required": []string{"payment_id"},
			},
		},
		{
			"name":        "verify_downstream_signature",
			"description": "Verify an outbound X-Payment-Signature header (t=...,v1=...) against a raw JSON body using the configured WEBHOOK_SIGNING_SECRET.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"signature_header": map[string]any{"type": "string", "description": "Value of X-Payment-Signature header"},
					"raw_body":         map[string]any{"type": "string", "description": "Exact raw JSON body received"},
					"secret":           map[string]any{"type": "string", "description": "Optional secret override; defaults to server WEBHOOK_SIGNING_SECRET"},
				},
				"required": []string{"signature_header", "raw_body"},
			},
		},
		{
			"name":        "get_integration_guide",
			"description": "Return the complete AI integration guide (API contract, State Machine, Supabase schema isolation, and HMAC verification examples).",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
	}
}

func resourceDefinitions() []map[string]any {
	return []map[string]any{
		{
			"uri":         "payment://guide/ai",
			"name":        "Payment Gateway AI Integration Guide",
			"description": "Complete API contract, state machine, webhook HMAC verification, and onboarding guide for AI agents.",
			"mimeType":    "text/markdown",
		},
		{
			"uri":         "payment://guide/mcp",
			"name":        "Payment Gateway MCP Setup Guide",
			"description": "Instructions to connect AI agents via Streamable HTTP (/mcp) or stdio.",
			"mimeType":    "text/markdown",
		},
		{
			"uri":         "payment://schema/sql",
			"name":        "Supabase PostgreSQL Schema (payments)",
			"description": "SQL migration creating the isolated `payments` schema on shared Supabase PostgreSQL.",
			"mimeType":    "text/sql",
		},
	}
}

func (s *Server) handleResourceRead(req rpcRequest) rpcResponse {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid params"}}
	}

	var path, mime string
	switch params.URI {
	case "payment://guide/ai":
		path, mime = s.cfg.GuidePath, "text/markdown"
	case "payment://guide/mcp":
		path, mime = s.cfg.MCPGuidePath, "text/markdown"
	case "payment://schema/sql":
		path, mime = s.cfg.SchemaPath, "text/sql"
	default:
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "unknown resource URI: " + params.URI}}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32603, Message: "failed to read resource: " + err.Error()}}
	}

	return rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"contents": []map[string]any{
				{
					"uri":      params.URI,
					"mimeType": mime,
					"text":     string(data),
				},
			},
		},
	}
}

func (s *Server) handleToolCall(ctx context.Context, req rpcRequest) rpcResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid tool call params"}}
	}

	var text string
	var isErr bool

	switch params.Name {
	case "check_health":
		text, isErr = s.callAPI(ctx, http.MethodGet, "/health", "", nil)
	case "create_payment":
		var args struct {
			IdempotencyKey  string `json:"idempotency_key"`
			Provider        string `json:"provider"`
			MerchantOrderID string `json:"merchant_order_id"`
			Amount          int64  `json:"amount"`
			Currency        string `json:"currency"`
			Description     string `json:"description"`
			CallbackURL     string `json:"callback_url"`
			ReturnURL       string `json:"return_url"`
			CancelURL       string `json:"cancel_url"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			text, isErr = "invalid arguments: "+err.Error(), true
		} else {
			payload := map[string]any{
				"provider":          args.Provider,
				"merchant_order_id": args.MerchantOrderID,
				"amount":            args.Amount,
				"currency":          args.Currency,
				"description":       args.Description,
				"callback_url":      args.CallbackURL,
				"return_url":        args.ReturnURL,
				"cancel_url":        args.CancelURL,
			}
			text, isErr = s.callAPI(ctx, http.MethodPost, "/api/v1/payments", args.IdempotencyKey, payload)
		}
	case "get_payment":
		var args struct {
			PaymentID string `json:"payment_id"`
			Sync      bool   `json:"sync"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil || args.PaymentID == "" {
			text, isErr = "payment_id is required", true
		} else {
			path := "/api/v1/payments/" + url.PathEscape(args.PaymentID)
			if args.Sync {
				path += "?sync=true"
			}
			text, isErr = s.callAPI(ctx, http.MethodGet, path, "", nil)
		}
	case "refund_payment":
		var args struct {
			PaymentID string `json:"payment_id"`
			Amount    int64  `json:"amount"`
			Reason    string `json:"reason"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil || args.PaymentID == "" {
			text, isErr = "payment_id is required", true
		} else {
			path := "/api/v1/payments/" + url.PathEscape(args.PaymentID) + "/refund"
			text, isErr = s.callAPI(ctx, http.MethodPost, path, "", map[string]any{
				"amount": args.Amount,
				"reason": args.Reason,
			})
		}
	case "verify_downstream_signature":
		var args struct {
			SignatureHeader string `json:"signature_header"`
			RawBody         string `json:"raw_body"`
			Secret          string `json:"secret"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			text, isErr = "invalid arguments: "+err.Error(), true
		} else {
			secret := args.Secret
			if secret == "" {
				secret = s.cfg.WebhookSigningSecret
			}
			valid := forwarder.VerifySignature(secret, args.SignatureHeader, []byte(args.RawBody))
			b, _ := json.Marshal(map[string]any{"valid": valid})
			text = string(b)
		}
	case "get_integration_guide":
		data, err := os.ReadFile(s.cfg.GuidePath)
		if err != nil {
			text, isErr = "failed to read AI_GUIDE.md: "+err.Error(), true
		} else {
			text = string(data)
		}
	default:
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "unknown tool: " + params.Name}}
	}

	return rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": text},
			},
			"isError": isErr,
		},
	}
}

func (s *Server) callAPI(ctx context.Context, method, path, idempotencyKey string, body any) (string, bool) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err.Error(), true
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, s.cfg.BaseURL+path, bodyReader)
	if err != nil {
		return err.Error(), true
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	apiKey := s.cfg.APIKey
	if apiKey == "" && len(s.cfg.APIKeys) > 0 {
		apiKey = s.cfg.APIKeys[0]
	}
	if apiKey != "" {
		req.Header.Set("X-API-Key", apiKey)
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "HTTP request failed: " + err.Error(), true
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "failed to read response: " + err.Error(), true
	}
	return string(respBytes), resp.StatusCode >= 400
}
