package stripe

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"payment-gateway/internal/domain"
)

const (
	SignatureHeader   = "Stripe-Signature"
	DefaultTolerance  = 5 * time.Minute
)

// Config holds Stripe API credentials.
type Config struct {
	APIBaseURL    string
	SecretKey     string
	WebhookSecret string
	Tolerance     time.Duration
}

// Adapter implements domain.PaymentProvider for Stripe Checkout.
type Adapter struct {
	cfg        Config
	httpClient *http.Client
	nowFunc    func() time.Time
}

// New creates a Stripe Checkout adapter.
func New(cfg Config, httpClient *http.Client) *Adapter {
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = "https://api.stripe.com"
	}
	cfg.APIBaseURL = strings.TrimRight(cfg.APIBaseURL, "/")
	if cfg.Tolerance <= 0 {
		cfg.Tolerance = DefaultTolerance
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &Adapter{
		cfg:        cfg,
		httpClient: httpClient,
		nowFunc:    time.Now,
	}
}

func (a *Adapter) Name() string {
	return "stripe"
}

// CreatePayment creates a Stripe Checkout Session via POST /v1/checkout/sessions.
func (a *Adapter) CreatePayment(ctx context.Context, req domain.CreatePaymentInput) (*domain.UnifiedPaymentResponse, error) {
	form := url.Values{}
	form.Set("mode", "payment")
	form.Set("success_url", req.ReturnURL)
	form.Set("cancel_url", req.CancelURL)
	form.Set("client_reference_id", req.PaymentID)
	form.Set("line_items[0][price_data][currency]", strings.ToLower(req.Currency))
	form.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(req.Amount, 10))
	productName := req.Description
	if productName == "" {
		productName = "Order " + req.MerchantOrderID
	}
	form.Set("line_items[0][price_data][product_data][name]", productName)
	form.Set("line_items[0][quantity]", "1")
	form.Set("metadata[payment_id]", req.PaymentID)
	form.Set("metadata[merchant_order_id]", req.MerchantOrderID)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.APIBaseURL+"/v1/checkout/sessions", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Authorization", "Bearer "+a.cfg.SecretKey)
	httpReq.Header.Set("Idempotency-Key", req.PaymentID)

	resp, err := a.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("%w: stripe create session failed: %v", domain.ErrProviderFailure, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: stripe read response failed: %v", domain.ErrProviderFailure, err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("%w: stripe HTTP %d: %s", domain.ErrProviderFailure, resp.StatusCode, string(respBytes))
	}

	var session struct {
		ID        string `json:"id"`
		URL       string `json:"url"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := json.Unmarshal(respBytes, &session); err != nil {
		return nil, fmt.Errorf("%w: stripe invalid JSON: %v", domain.ErrProviderFailure, err)
	}

	var expiresAt *time.Time
	if session.ExpiresAt > 0 {
		t := time.Unix(session.ExpiresAt, 0).UTC()
		expiresAt = &t
	}

	return &domain.UnifiedPaymentResponse{
		ProviderTxID: session.ID,
		CheckoutURL:  session.URL,
		Status:       domain.StatusPending,
		ExpiresAt:    expiresAt,
	}, nil
}

// ComputeSignature computes Stripe's v1 HMAC-SHA256 signature over "<timestamp>.<rawBody>".
func ComputeSignature(secret string, timestamp int64, rawBody []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(rawBody)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyWebhook verifies Stripe's `Stripe-Signature: t=...,v1=...` header over the exact raw body
// and enforces replay-attack timestamp tolerance.
func (a *Adapter) VerifyWebhook(_ context.Context, headers http.Header, rawBody []byte) (*domain.UnifiedWebhookEvent, error) {
	sigHeader := headers.Get(SignatureHeader)
	if sigHeader == "" {
		return nil, fmt.Errorf("%w: missing %s header", domain.ErrInvalidSignature, SignatureHeader)
	}

	var ts int64
	var v1Sigs []string
	for _, part := range strings.Split(sigHeader, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "t":
			parsed, err := strconv.ParseInt(kv[1], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid timestamp in %s", domain.ErrInvalidSignature, SignatureHeader)
			}
			ts = parsed
		case "v1":
			v1Sigs = append(v1Sigs, kv[1])
		}
	}

	if ts == 0 || len(v1Sigs) == 0 {
		return nil, fmt.Errorf("%w: malformed %s header", domain.ErrInvalidSignature, SignatureHeader)
	}

	age := a.nowFunc().Sub(time.Unix(ts, 0))
	if age < -a.cfg.Tolerance || age > a.cfg.Tolerance {
		return nil, fmt.Errorf("%w: stripe webhook timestamp outside tolerance", domain.ErrInvalidSignature)
	}

	expected := ComputeSignature(a.cfg.WebhookSecret, ts, rawBody)
	matched := false
	for _, candidate := range v1Sigs {
		if hmac.Equal([]byte(strings.ToLower(candidate)), []byte(expected)) {
			matched = true
			break
		}
	}
	if !matched {
		return nil, fmt.Errorf("%w: stripe v1 HMAC mismatch", domain.ErrInvalidSignature)
	}

	var evt struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Created int64  `json:"created"`
		Data    struct {
			Object struct {
				ID            string `json:"id"`
				PaymentIntent string `json:"payment_intent"`
				AmountTotal   int64  `json:"amount_total"`
				Currency      string `json:"currency"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawBody, &evt); err != nil {
		return nil, fmt.Errorf("%w: invalid stripe event JSON: %v", domain.ErrInvalidInput, err)
	}

	status, ok := mapEventType(evt.Type)
	if !ok {
		return nil, fmt.Errorf("%w: unsupported stripe event type %q", domain.ErrInvalidInput, evt.Type)
	}

	occurredAt := time.Now().UTC()
	if evt.Created > 0 {
		occurredAt = time.Unix(evt.Created, 0).UTC()
	}

	return &domain.UnifiedWebhookEvent{
		Provider:        a.Name(),
		ProviderEventID: evt.ID,
		ProviderTxID:    evt.Data.Object.ID,
		Status:          status,
		Amount:          evt.Data.Object.AmountTotal,
		Currency:        strings.ToUpper(evt.Data.Object.Currency),
		OccurredAt:      occurredAt,
	}, nil
}

// QueryTransaction polls GET /v1/checkout/sessions/{id}.
func (a *Adapter) QueryTransaction(ctx context.Context, providerTxID string) (*domain.UnifiedStatus, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.APIBaseURL+"/v1/checkout/sessions/"+providerTxID, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+a.cfg.SecretKey)

	resp, err := a.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("%w: stripe query failed: %v", domain.ErrProviderFailure, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: stripe read query response failed: %v", domain.ErrProviderFailure, err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("%w: stripe query HTTP %d", domain.ErrProviderFailure, resp.StatusCode)
	}

	var session struct {
		ID            string `json:"id"`
		Status        string `json:"status"`
		PaymentStatus string `json:"payment_status"`
		AmountTotal   int64  `json:"amount_total"`
		Currency      string `json:"currency"`
	}
	if err := json.Unmarshal(respBytes, &session); err != nil {
		return nil, fmt.Errorf("%w: stripe invalid session JSON: %v", domain.ErrProviderFailure, err)
	}

	status := domain.StatusPending
	switch {
	case session.PaymentStatus == "paid":
		status = domain.StatusSucceeded
	case session.Status == "expired":
		status = domain.StatusExpired
	case session.Status == "open":
		status = domain.StatusPending
	}

	return &domain.UnifiedStatus{
		ProviderTxID: session.ID,
		Status:       status,
		Amount:       session.AmountTotal,
		Currency:     strings.ToUpper(session.Currency),
	}, nil
}

// Refund initiates a Stripe refund via POST /v1/refunds.
func (a *Adapter) Refund(ctx context.Context, req domain.RefundInput) (*domain.RefundResponse, error) {
	form := url.Values{}
	form.Set("payment_intent", req.ProviderTxID)
	if req.Amount > 0 {
		form.Set("amount", strconv.FormatInt(req.Amount, 10))
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.APIBaseURL+"/v1/refunds", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Authorization", "Bearer "+a.cfg.SecretKey)

	resp, err := a.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("%w: stripe refund failed: %v", domain.ErrProviderFailure, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: stripe read refund response failed: %v", domain.ErrProviderFailure, err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("%w: stripe refund HTTP %d: %s", domain.ErrProviderFailure, resp.StatusCode, string(respBytes))
	}

	var ref struct {
		ID     string `json:"id"`
		Amount int64  `json:"amount"`
	}
	if err := json.Unmarshal(respBytes, &ref); err != nil {
		return nil, fmt.Errorf("%w: stripe invalid refund JSON: %v", domain.ErrProviderFailure, err)
	}

	return &domain.RefundResponse{
		ProviderRefundID: ref.ID,
		Status:           domain.StatusRefunded,
		Amount:           ref.Amount,
	}, nil
}

func mapEventType(eventType string) (domain.PaymentStatus, bool) {
	switch eventType {
	case "checkout.session.completed", "checkout.session.async_payment_succeeded":
		return domain.StatusSucceeded, true
	case "checkout.session.async_payment_failed":
		return domain.StatusFailed, true
	case "checkout.session.expired":
		return domain.StatusExpired, true
	case "charge.refunded":
		return domain.StatusRefunded, true
	default:
		return "", false
	}
}
