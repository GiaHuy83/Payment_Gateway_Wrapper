package httpserver_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	httpserver "payment-gateway/internal/adapter/http"
	"payment-gateway/internal/adapter/provider"
	"payment-gateway/internal/adapter/provider/vnpay"
	"payment-gateway/internal/adapter/storage/memory"
	"payment-gateway/internal/domain"
	"payment-gateway/internal/service"
)

func newTestServer(t *testing.T) (*httpserver.Server, string) {
	t.Helper()
	vnpSecret := "VNPAY_HTTP_TEST_SECRET"
	repo := memory.New()
	reg := provider.NewRegistry()
	if err := reg.Register(vnpay.New(vnpay.Config{
		TmnCode:    "DEMO",
		HashSecret: vnpSecret,
	})); err != nil {
		t.Fatalf("register vnpay: %v", err)
	}
	svc := service.NewPaymentService(repo, reg, nil, "http://localhost:8080", nil)
	return httpserver.New(svc, []string{"secret-api-key"}, reg.List(), nil), vnpSecret
}

func TestHTTP_AuthIdempotencyAndRawBodyWebhook(t *testing.T) {
	srv, vnpSecret := newTestServer(t)

	// 1. GET /health (public) -> 200 OK
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /health = %d, want 200", rec.Code)
	}

	// 2. POST /api/v1/payments without X-API-Key -> 401
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing API key = %d, want 401", rec.Code)
	}

	// 3. POST /api/v1/payments without Idempotency-Key -> 400
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(`{}`))
	req.Header.Set("X-API-Key", "secret-api-key")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing Idempotency-Key = %d, want 400", rec.Code)
	}

	// 4. Valid POST /api/v1/payments (VNPay) -> 201 Created
	payload := `{"provider":"vnpay","merchant_order_id":"ORD-1","amount":20000,"currency":"VND","return_url":"https://app.example/return"}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", bytes.NewBufferString(payload))
	req.Header.Set("X-API-Key", "secret-api-key")
	req.Header.Set("Idempotency-Key", "http-idem-1")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/payments = %d, want 201: %s", rec.Code, rec.Body.String())
	}

	var created domain.Payment
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal created payment: %v", err)
	}

	// 5. POST /api/v1/webhooks/vnpay with exact raw HMAC-SHA512 signed IPN body -> 200 OK
	params := map[string]string{
		"vnp_TmnCode":           "DEMO",
		"vnp_Amount":            "2000000",
		"vnp_TxnRef":            created.ProviderTxID,
		"vnp_TransactionNo":     "1449988",
		"vnp_ResponseCode":      "00",
		"vnp_TransactionStatus": "00",
	}
	q, hash := vnpay.SignParams(vnpSecret, params)
	rawWebhook := []byte(q + "&vnp_SecureHash=" + hash)

	whReq := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/vnpay", bytes.NewReader(rawWebhook))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, whReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/webhooks/vnpay = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// 6. GET /api/v1/payments/{id} reflects SUCCEEDED -> 200 OK
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/payments/"+created.ID, nil)
	getReq.Header.Set("X-API-Key", "secret-api-key")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, getReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/payments/{id} = %d, want 200", rec.Code)
	}
	var fetched domain.Payment
	if err := json.Unmarshal(rec.Body.Bytes(), &fetched); err != nil {
		t.Fatalf("unmarshal fetched payment: %v", err)
	}
	if fetched.Status != domain.StatusSucceeded {
		t.Fatalf("got status %s, want SUCCEEDED", fetched.Status)
	}
}
