package forwarder_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"payment-gateway/internal/adapter/forwarder"
	"payment-gateway/internal/adapter/storage/memory"
	"payment-gateway/internal/domain"
)

func TestForwarder_HMACSigningAndExponentialRetry(t *testing.T) {
	secret := "downstream-hmac-secret"
	var attempts atomic.Int32
	var receivedSig string
	var receivedBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		body, _ := io.ReadAll(r.Body)
		if n < 3 {
			// Simulate transient 503 on first 2 attempts
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		receivedSig = r.Header.Get(forwarder.SignatureHeader)
		receivedBody = body
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	repo := memory.New()
	fwd := forwarder.New(secret, 4, 10*time.Millisecond, srv.Client(), repo, nil)

	fwd.Enqueue(srv.URL, domain.DownstreamWebhookPayload{
		EventID:         "evt_test_1",
		EventType:       "payment.succeeded",
		Timestamp:       time.Now().UTC().Unix(),
		PaymentID:       "pay_123",
		MerchantOrderID: "ORD-123",
		Provider:        "mock",
		ProviderTxID:    "mock_tx_123",
		Status:          domain.StatusSucceeded,
		Amount:          100000,
		Currency:        "VND",
	})
	fwd.Wait()

	if got := attempts.Load(); got != 3 {
		t.Fatalf("expected 3 attempts (2 retries + 1 success), got %d", got)
	}
	if !forwarder.VerifySignature(secret, receivedSig, receivedBody) {
		t.Fatalf("downstream HMAC-SHA256 signature verification failed: header=%q", receivedSig)
	}
	if forwarder.VerifySignature("wrong-secret", receivedSig, receivedBody) {
		t.Fatal("verification must fail with wrong secret")
	}

	deliveries := repo.Deliveries()
	if len(deliveries) != 1 || deliveries[0].Status != "DELIVERED" || deliveries[0].AttemptCount != 3 {
		t.Fatalf("unexpected delivery audit record: %+v", deliveries)
	}
}
