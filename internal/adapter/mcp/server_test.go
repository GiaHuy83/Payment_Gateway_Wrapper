package mcp_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	httpserver "payment-gateway/internal/adapter/http"
	"payment-gateway/internal/adapter/mcp"
	"payment-gateway/internal/adapter/provider"
	"payment-gateway/internal/adapter/provider/vnpay"
	"payment-gateway/internal/adapter/storage/memory"
	"payment-gateway/internal/service"
)

func TestMCP_StreamableHTTP(t *testing.T) {
	repo := memory.New()
	reg := provider.NewRegistry()
	_ = reg.Register(vnpay.New(vnpay.Config{TmnCode: "DEMO", HashSecret: "SECRET"}))
	svc := service.NewPaymentService(repo, reg, nil, "http://localhost:8080", nil)
	apiSrv := httpserver.New(svc, []string{"test-key"}, reg.List(), nil)

	mcpSrv := mcp.NewServer(mcp.Config{
		BaseURL:              "http://localhost:8080",
		APIKey:               "test-key",
		APIKeys:              []string{"test-key"},
		WebhookSigningSecret: "wh-secret",
	}, mcp.NewInProcessClient(apiSrv))

	// 1. Unauthorized without API key -> 401
	rec := httptest.NewRecorder()
	mcpSrv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /mcp without key = %d, want 401", rec.Code)
	}

	// 2. GET /mcp discovery with Bearer token -> 200
	req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer test-key")
	rec = httptest.NewRecorder()
	mcpSrv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /mcp = %d, want 200", rec.Code)
	}

	// 3. POST /mcp tools/list -> 200
	rpcCall := func(method string, params any) map[string]any {
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  method,
			"params":  params,
		})
		r := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
		r.Header.Set("X-API-Key", "test-key")
		w := httptest.NewRecorder()
		mcpSrv.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("POST /mcp %s = %d, want 200: %s", method, w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal rpc response: %v", err)
		}
		return out
	}

	initResp := rpcCall("initialize", map[string]any{})
	if initResp["error"] != nil {
		t.Fatalf("initialize error: %v", initResp["error"])
	}

	toolsResp := rpcCall("tools/list", map[string]any{})
	if toolsResp["error"] != nil {
		t.Fatalf("tools/list error: %v", toolsResp["error"])
	}

	healthResp := rpcCall("tools/call", map[string]any{
		"name":      "check_health",
		"arguments": map[string]any{},
	})
	if healthResp["error"] != nil {
		t.Fatalf("check_health error: %v", healthResp["error"])
	}
}
