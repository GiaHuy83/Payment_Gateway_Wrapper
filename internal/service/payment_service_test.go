package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"payment-gateway/internal/adapter/provider"
	"payment-gateway/internal/adapter/provider/payos"
	"payment-gateway/internal/adapter/provider/vnpay"
	"payment-gateway/internal/adapter/storage/memory"
	"payment-gateway/internal/domain"
	"payment-gateway/internal/service"
)

type captureForwarder struct {
	events []domain.DownstreamWebhookPayload
}

func (c *captureForwarder) Enqueue(_ string, payload domain.DownstreamWebhookPayload) {
	c.events = append(c.events, payload)
}

func TestCreatePayment_StrictIdempotency(t *testing.T) {
	var payosCreateCalls atomic.Int32
	payosServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v2/payment-requests" {
			payosCreateCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": "00",
				"desc": "success",
				"data": map[string]any{
					"paymentLinkId": "pl_real_1001",
					"orderCode":     1001,
					"checkoutUrl":   "https://pay.payos.vn/web/pl_real_1001",
					"qrCode":        "00020101021238570010A000000727",
					"status":        "PENDING",
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer payosServer.Close()

	repo := memory.New()
	reg := provider.NewRegistry()
	_ = reg.Register(payos.New(payos.Config{
		BaseURL:     payosServer.URL,
		ClientID:    "cid",
		APIKey:      "akey",
		ChecksumKey: "checksum-secret",
	}, payosServer.Client()))

	svc := service.NewPaymentService(repo, reg, &captureForwarder{}, "http://localhost:8080", nil)
	ctx := context.Background()

	req := domain.CreatePaymentRequest{
		Provider:        "payos",
		MerchantOrderID: "1001",
		Amount:          150000,
		Currency:        "VND",
		Description:     "Pro Plan",
		CallbackURL:     "https://merchant.example/webhook",
		ReturnURL:       "https://merchant.example/return",
		CancelURL:       "https://merchant.example/cancel",
	}

	// 1. First creation
	p1, replayed1, err := svc.CreatePayment(ctx, "idem-key-001", req)
	if err != nil {
		t.Fatalf("first CreatePayment failed: %v", err)
	}
	if replayed1 {
		t.Fatal("expected replayed=false on first call")
	}

	// 2. Retry with identical Idempotency-Key + identical payload -> must replay without calling PayOS again
	p2, replayed2, err := svc.CreatePayment(ctx, "idem-key-001", req)
	if err != nil {
		t.Fatalf("second CreatePayment failed: %v", err)
	}
	if !replayed2 {
		t.Fatal("expected replayed=true on retry")
	}
	if p1.ID != p2.ID || p1.ProviderTxID != p2.ProviderTxID {
		t.Fatalf("replayed payment mismatch: %s vs %s", p1.ID, p2.ID)
	}
	if got := payosCreateCalls.Load(); got != 1 {
		t.Fatalf("expected PayOS CreatePayment called exactly 1 time, got %d", got)
	}

	// 3. Reusing the same Idempotency-Key with a DIFFERENT amount -> must return ErrIdempotencyConflict
	modified := req
	modified.Amount = 999000
	_, _, err = svc.CreatePayment(ctx, "idem-key-001", modified)
	if !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}
}

func TestProcessWebhook_IdempotencyAndOutOfOrderProtection(t *testing.T) {
	vnpSecret := "VNPAYTESTSECRET"
	repo := memory.New()
	reg := provider.NewRegistry()
	_ = reg.Register(vnpay.New(vnpay.Config{
		TmnCode:    "DEMO",
		HashSecret: vnpSecret,
	}))
	fwd := &captureForwarder{}
	svc := service.NewPaymentService(repo, reg, fwd, "http://localhost:8080", nil)
	ctx := context.Background()

	payment, _, err := svc.CreatePayment(ctx, "idem-wh-1", domain.CreatePaymentRequest{
		Provider:        "vnpay",
		MerchantOrderID: "ORD-2001",
		Amount:          50000,
		Currency:        "VND",
		CallbackURL:     "https://merchant.example/cb",
		ReturnURL:       "https://merchant.example/return",
	})
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}

	sendVNPayIPN := func(txNo, respCode string) (*domain.Payment, error) {
		params := map[string]string{
			"vnp_TmnCode":           "DEMO",
			"vnp_Amount":            "5000000",
			"vnp_TxnRef":            payment.ProviderTxID,
			"vnp_TransactionNo":     txNo,
			"vnp_ResponseCode":      respCode,
			"vnp_TransactionStatus": respCode,
		}
		q, hash := vnpay.SignParams(vnpSecret, params)
		return svc.ProcessWebhook(ctx, "vnpay", http.Header{}, []byte(q+"&vnp_SecureHash="+hash))
	}

	// 1. Valid transition: PENDING -> SUCCEEDED
	updated, err := sendVNPayIPN("VNP_TX_01", "00")
	if err != nil {
		t.Fatalf("ProcessWebhook SUCCEEDED failed: %v", err)
	}
	if updated.Status != domain.StatusSucceeded {
		t.Fatalf("got status %s, want SUCCEEDED", updated.Status)
	}
	if len(fwd.events) != 1 {
		t.Fatalf("expected 1 downstream webhook forwarded, got %d", len(fwd.events))
	}

	// 2. Duplicate webhook with same vnp_TransactionNo -> idempotent no-op, must NOT forward again
	_, err = sendVNPayIPN("VNP_TX_01", "00")
	if err != nil {
		t.Fatalf("duplicate webhook should be ignored cleanly, got: %v", err)
	}
	if len(fwd.events) != 1 {
		t.Fatalf("duplicate webhook must not trigger a second forward; got %d", len(fwd.events))
	}

	// 3. Out-of-order webhook trying to revert SUCCEEDED -> FAILED -> MUST be rejected
	_, err = sendVNPayIPN("VNP_TX_LATE_FAIL", "24")
	if !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition on SUCCEEDED -> FAILED, got %v", err)
	}

	current, err := svc.GetPayment(ctx, payment.ID, false)
	if err != nil {
		t.Fatalf("GetPayment: %v", err)
	}
	if current.Status != domain.StatusSucceeded {
		t.Fatalf("status corrupted: got %s, want SUCCEEDED", current.Status)
	}
}

func TestGetPayment_SyncWithProvider(t *testing.T) {
	payosServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v2/payment-requests" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": "00",
				"desc": "success",
				"data": map[string]any{
					"paymentLinkId": "pl_sync_99",
					"orderCode":     99,
					"checkoutUrl":   "https://pay.payos.vn/web/pl_sync_99",
					"status":        "PENDING",
				},
			})
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v2/payment-requests/") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": "00",
				"desc": "success",
				"data": map[string]any{
					"id":     "pl_sync_99",
					"amount": 75000,
					"status": "PAID",
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer payosServer.Close()

	repo := memory.New()
	reg := provider.NewRegistry()
	_ = reg.Register(payos.New(payos.Config{
		BaseURL:     payosServer.URL,
		ClientID:    "cid",
		APIKey:      "akey",
		ChecksumKey: "checksum-secret",
	}, payosServer.Client()))
	fwd := &captureForwarder{}
	svc := service.NewPaymentService(repo, reg, fwd, "http://localhost:8080", nil)
	ctx := context.Background()

	payment, _, err := svc.CreatePayment(ctx, "idem-sync-1", domain.CreatePaymentRequest{
		Provider:        "payos",
		MerchantOrderID: "99",
		Amount:          75000,
		Currency:        "VND",
		CallbackURL:     "https://merchant.example/cb",
	})
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}

	synced, err := svc.GetPayment(ctx, payment.ID, true)
	if err != nil {
		t.Fatalf("GetPayment(sync=true): %v", err)
	}
	if synced.Status != domain.StatusSucceeded {
		t.Fatalf("got status %s, want SUCCEEDED", synced.Status)
	}
	if len(fwd.events) != 1 {
		t.Fatalf("expected 1 downstream webhook after sync transition, got %d", len(fwd.events))
	}
}
