package provider_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"payment-gateway/internal/adapter/provider/payos"
	"payment-gateway/internal/adapter/provider/stripe"
	"payment-gateway/internal/adapter/provider/vnpay"
	"payment-gateway/internal/domain"
)

func TestPayOSWebhookSignatureVerification(t *testing.T) {
	checksumKey := "payos-checksum-secret"
	adapter := payos.New(payos.Config{ChecksumKey: checksumKey}, nil)

	data := map[string]any{
		"orderCode":     123456,
		"amount":        50000,
		"paymentLinkId": "pl_abc123",
		"reference":     "FT240001",
		"description":   "Order 123456",
	}
	sig := payos.SignData(checksumKey, data)

	body, _ := json.Marshal(map[string]any{
		"code":      "00",
		"desc":      "success",
		"success":   true,
		"data":      data,
		"signature": sig,
	})

	evt, err := adapter.VerifyWebhook(context.Background(), http.Header{}, body)
	if err != nil {
		t.Fatalf("valid PayOS webhook rejected: %v", err)
	}
	if evt.Status != domain.StatusSucceeded || evt.ProviderTxID != "pl_abc123" || evt.ProviderEventID != "FT240001" {
		t.Fatalf("unexpected PayOS event: %+v", evt)
	}

	// Wrong signature must fail
	badBody, _ := json.Marshal(map[string]any{
		"code":      "00",
		"desc":      "success",
		"success":   true,
		"data":      data,
		"signature": "deadbeef",
	})
	if _, err := adapter.VerifyWebhook(context.Background(), http.Header{}, badBody); !errors.Is(err, domain.ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for bad PayOS signature, got %v", err)
	}
}

func TestVNPayWebhookSignatureVerification(t *testing.T) {
	secret := "VNPAYSECRETKEY123"
	adapter := vnpay.New(vnpay.Config{HashSecret: secret})

	params := map[string]string{
		"vnp_TmnCode":           "DEMO",
		"vnp_Amount":            "10000000",
		"vnp_TxnRef":            "pay_999",
		"vnp_TransactionNo":     "1442255",
		"vnp_ResponseCode":      "00",
		"vnp_TransactionStatus": "00",
	}
	query, hash := vnpay.SignParams(secret, params)
	raw := []byte(query + "&vnp_SecureHash=" + hash)

	evt, err := adapter.VerifyWebhook(context.Background(), http.Header{}, raw)
	if err != nil {
		t.Fatalf("valid VNPay IPN rejected: %v", err)
	}
	if evt.Status != domain.StatusSucceeded || evt.Amount != 100000 || evt.ProviderTxID != "pay_999" {
		t.Fatalf("unexpected VNPay event: %+v", evt)
	}

	// Tampered amount must fail HMAC-SHA512 check
	tampered := []byte(query + "&vnp_Amount=99999999&vnp_SecureHash=" + hash)
	if _, err := adapter.VerifyWebhook(context.Background(), http.Header{}, tampered); !errors.Is(err, domain.ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for tampered VNPay payload, got %v", err)
	}
}

func TestStripeWebhookSignatureVerification(t *testing.T) {
	secret := "whsec_test_12345"
	adapter := stripe.New(stripe.Config{WebhookSecret: secret, Tolerance: 5 * time.Minute}, nil)

	rawBody := []byte(`{"id":"evt_stripe_1","type":"checkout.session.completed","created":1700000000,"data":{"object":{"id":"cs_test_1","amount_total":2500,"currency":"usd"}}}`)
	now := time.Now().Unix()
	v1 := stripe.ComputeSignature(secret, now, rawBody)

	headers := make(http.Header)
	headers.Set(stripe.SignatureHeader, fmt.Sprintf("t=%d,v1=%s", now, v1))

	evt, err := adapter.VerifyWebhook(context.Background(), headers, rawBody)
	if err != nil {
		t.Fatalf("valid Stripe webhook rejected: %v", err)
	}
	if evt.Status != domain.StatusSucceeded || evt.ProviderTxID != "cs_test_1" || evt.Currency != "USD" {
		t.Fatalf("unexpected Stripe event: %+v", evt)
	}

	// Expired timestamp (replay attack) must be rejected
	oldTs := time.Now().Add(-10 * time.Minute).Unix()
	oldSig := stripe.ComputeSignature(secret, oldTs, rawBody)
	oldHeaders := make(http.Header)
	oldHeaders.Set(stripe.SignatureHeader, fmt.Sprintf("t=%d,v1=%s", oldTs, oldSig))
	if _, err := adapter.VerifyWebhook(context.Background(), oldHeaders, rawBody); !errors.Is(err, domain.ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for expired Stripe timestamp, got %v", err)
	}
}
