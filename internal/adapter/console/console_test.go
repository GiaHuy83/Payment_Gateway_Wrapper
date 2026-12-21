package console_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"payment-gateway/internal/adapter/console"
	"payment-gateway/internal/adapter/provider"
	"payment-gateway/internal/adapter/storage/memory"
	"payment-gateway/internal/service"
)

func TestConsole_DynamicProviderKeysAndTransactions(t *testing.T) {
	repo := memory.New()
	reg := provider.NewRegistry()
	svc := service.NewPaymentService(repo, reg, nil, "http://localhost:8080", nil)
	h := console.NewHandler(svc, []string{"admin-key"}, "http://localhost:8080", "http://localhost:8080", "payments")

	// 1. GET /console serves HTML UI (200 OK)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/console", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /console = %d, want 200", rec.Code)
	}

	// 2. Unauthorized API request -> 401
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/console/api/overview", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /console/api/overview without key = %d, want 401", rec.Code)
	}

	// 3. PUT /console/api/providers/vnpay hot-reloads VNPay into ProviderRegistry
	saveBody := `{"enabled":true,"config":{"tmn_code":"DEMO123","hash_secret":"SUPERSECRET999"}}`
	req := httptest.NewRequest(http.MethodPut, "/console/api/providers/vnpay", bytes.NewBufferString(saveBody))
	req.Header.Set("X-API-Key", "admin-key")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /console/api/providers/vnpay = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Verify provider is now active in registry
	if _, err := reg.Get("vnpay"); err != nil {
		t.Fatalf("expected vnpay to be hot-reloaded in registry, got err: %v", err)
	}

	// 4. GET /console/api/providers returns masked secret
	req = httptest.NewRequest(http.MethodGet, "/console/api/providers", nil)
	req.Header.Set("X-API-Key", "admin-key")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /console/api/providers = %d, want 200", rec.Code)
	}
	var provResp struct {
		Providers []struct {
			Provider string            `json:"provider"`
			Enabled  bool              `json:"enabled"`
			Config   map[string]string `json:"config"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &provResp); err != nil {
		t.Fatalf("unmarshal providers: %v", err)
	}
	for _, p := range provResp.Providers {
		if p.Provider == "vnpay" {
			if p.Config["hash_secret"] == "SUPERSECRET999" {
				t.Fatal("hash_secret must be masked in GET /console/api/providers")
			}
			if !p.Enabled {
				t.Fatal("expected vnpay enabled=true")
			}
		}
	}
}
