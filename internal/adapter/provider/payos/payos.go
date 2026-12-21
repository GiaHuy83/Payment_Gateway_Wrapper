package payos

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"payment-gateway/internal/domain"
)

// Config holds PayOS v2 API credentials.
type Config struct {
	BaseURL     string
	ClientID    string
	APIKey      string
	ChecksumKey string
}

// Adapter implements domain.PaymentProvider for PayOS (Vietnam QR / Bank Transfer).
type Adapter struct {
	cfg        Config
	httpClient *http.Client
}

// New creates a PayOS v2 adapter.
func New(cfg Config, httpClient *http.Client) *Adapter {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api-merchant.payos.vn"
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &Adapter{cfg: cfg, httpClient: httpClient}
}

func (a *Adapter) Name() string {
	return "payos"
}

type createLinkRequest struct {
	OrderCode   int64  `json:"orderCode"`
	Amount      int64  `json:"amount"`
	Description string `json:"description"`
	CancelURL   string `json:"cancelUrl"`
	ReturnURL   string `json:"returnUrl"`
	Signature   string `json:"signature"`
}

type createLinkResponse struct {
	Code string `json:"code"`
	Desc string `json:"desc"`
	Data struct {
		PaymentLinkID string `json:"paymentLinkId"`
		OrderCode     int64  `json:"orderCode"`
		CheckoutURL   string `json:"checkoutUrl"`
		QRCode        string `json:"qrCode"`
		Status        string `json:"status"`
		ExpiredAt     *int64 `json:"expiredAt,omitempty"`
	} `json:"data"`
}

// CreatePayment calls PayOS POST /v2/payment-requests.
func (a *Adapter) CreatePayment(ctx context.Context, req domain.CreatePaymentInput) (*domain.UnifiedPaymentResponse, error) {
	orderCode := deriveOrderCode(req.MerchantOrderID, req.PaymentID)
	desc := req.Description
	if len(desc) > 25 {
		desc = desc[:25] // PayOS bank transfer description limit
	}
	if desc == "" {
		desc = "Payment " + strconv.FormatInt(orderCode, 10)
	}

	// PayOS canonical create-payment signature:
	// amount=$amount&cancelUrl=$cancelUrl&description=$description&orderCode=$orderCode&returnUrl=$returnUrl
	sigData := map[string]any{
		"amount":      req.Amount,
		"cancelUrl":   req.CancelURL,
		"description": desc,
		"orderCode":   orderCode,
		"returnUrl":   req.ReturnURL,
	}

	body := createLinkRequest{
		OrderCode:   orderCode,
		Amount:      req.Amount,
		Description: desc,
		CancelURL:   req.CancelURL,
		ReturnURL:   req.ReturnURL,
		Signature:   SignData(a.cfg.ChecksumKey, sigData),
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.BaseURL+"/v2/payment-requests", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-client-id", a.cfg.ClientID)
	httpReq.Header.Set("x-api-key", a.cfg.APIKey)

	resp, err := a.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("%w: payos create request failed: %v", domain.ErrProviderFailure, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: payos read response failed: %v", domain.ErrProviderFailure, err)
	}

	var parsed createLinkResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("%w: payos invalid JSON response: %v", domain.ErrProviderFailure, err)
	}
	if resp.StatusCode >= 400 || parsed.Code != "00" {
		return nil, fmt.Errorf("%w: payos error code=%s desc=%s", domain.ErrProviderFailure, parsed.Code, parsed.Desc)
	}

	providerTxID := parsed.Data.PaymentLinkID
	if providerTxID == "" {
		providerTxID = strconv.FormatInt(orderCode, 10)
	}

	var expiresAt *time.Time
	if parsed.Data.ExpiredAt != nil && *parsed.Data.ExpiredAt > 0 {
		t := time.Unix(*parsed.Data.ExpiredAt, 0).UTC()
		expiresAt = &t
	}

	return &domain.UnifiedPaymentResponse{
		ProviderTxID: providerTxID,
		CheckoutURL:  parsed.Data.CheckoutURL,
		QRData:       parsed.Data.QRCode,
		Status:       mapStatus(parsed.Data.Status),
		ExpiresAt:    expiresAt,
	}, nil
}

type webhookEnvelope struct {
	Code      string         `json:"code"`
	Desc      string         `json:"desc"`
	Success   bool           `json:"success"`
	Data      map[string]any `json:"data"`
	Signature string         `json:"signature"`
}

// VerifyWebhook validates PayOS's HMAC-SHA256 signature over the sorted keys of `data`.
func (a *Adapter) VerifyWebhook(_ context.Context, _ http.Header, rawBody []byte) (*domain.UnifiedWebhookEvent, error) {
	var env webhookEnvelope
	dec := json.NewDecoder(bytes.NewReader(rawBody))
	dec.UseNumber()
	if err := dec.Decode(&env); err != nil {
		return nil, fmt.Errorf("%w: invalid payos webhook JSON: %v", domain.ErrInvalidInput, err)
	}
	if env.Signature == "" || len(env.Data) == 0 {
		return nil, fmt.Errorf("%w: missing payos signature or data", domain.ErrInvalidSignature)
	}

	expected := SignData(a.cfg.ChecksumKey, env.Data)
	if !hmac.Equal([]byte(strings.ToLower(env.Signature)), []byte(expected)) {
		return nil, fmt.Errorf("%w: payos HMAC mismatch", domain.ErrInvalidSignature)
	}

	providerTxID := stringifyValue(env.Data["paymentLinkId"])
	if providerTxID == "" {
		providerTxID = stringifyValue(env.Data["orderCode"])
	}
	reference := stringifyValue(env.Data["reference"])

	var amount int64
	if rawAmt, ok := env.Data["amount"]; ok {
		if n, err := strconv.ParseInt(stringifyValue(rawAmt), 10, 64); err == nil {
			amount = n
		}
	}

	status := domain.StatusFailed
	if env.Code == "00" && env.Success {
		status = domain.StatusSucceeded
	}

	return &domain.UnifiedWebhookEvent{
		Provider:        a.Name(),
		ProviderEventID: reference,
		ProviderTxID:    providerTxID,
		Status:          status,
		Amount:          amount,
		Currency:        "VND",
		FailureReason:   env.Desc,
		OccurredAt:      time.Now().UTC(),
	}, nil
}

// QueryTransaction polls PayOS GET /v2/payment-requests/{id}.
func (a *Adapter) QueryTransaction(ctx context.Context, providerTxID string) (*domain.UnifiedStatus, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.BaseURL+"/v2/payment-requests/"+providerTxID, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("x-client-id", a.cfg.ClientID)
	httpReq.Header.Set("x-api-key", a.cfg.APIKey)

	resp, err := a.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("%w: payos query failed: %v", domain.ErrProviderFailure, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: payos read query response failed: %v", domain.ErrProviderFailure, err)
	}

	var parsed struct {
		Code string `json:"code"`
		Desc string `json:"desc"`
		Data struct {
			ID     string `json:"id"`
			Amount int64  `json:"amount"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("%w: payos invalid query JSON: %v", domain.ErrProviderFailure, err)
	}
	if resp.StatusCode >= 400 || parsed.Code != "00" {
		return nil, fmt.Errorf("%w: payos query error code=%s desc=%s", domain.ErrProviderFailure, parsed.Code, parsed.Desc)
	}

	return &domain.UnifiedStatus{
		ProviderTxID: providerTxID,
		Status:       mapStatus(parsed.Data.Status),
		Amount:       parsed.Data.Amount,
		Currency:     "VND",
	}, nil
}

// Refund is not supported directly via PayOS standard merchant API.
func (a *Adapter) Refund(_ context.Context, _ domain.RefundInput) (*domain.RefundResponse, error) {
	return nil, domain.ErrRefundNotSupported
}

// SignData computes the PayOS canonical sorted-key HMAC-SHA256 hex signature.
func SignData(checksumKey string, data map[string]any) string {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, stringifyValue(data[k])))
	}
	canonical := strings.Join(parts, "&")

	mac := hmac.New(sha256.New, []byte(checksumKey))
	mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil))
}

func stringifyValue(v any) string {
	if v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		if val == "null" || val == "undefined" {
			return ""
		}
		return val
	case json.Number:
		return val.String()
	case int:
		return strconv.Itoa(val)
	case int64:
		return strconv.FormatInt(val, 10)
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(val)
	default:
		b, _ := json.Marshal(val)
		return string(b)
	}
}

func mapStatus(payosStatus string) domain.PaymentStatus {
	switch strings.ToUpper(payosStatus) {
	case "PAID":
		return domain.StatusSucceeded
	case "PROCESSING":
		return domain.StatusProcessing
	case "CANCELLED":
		return domain.StatusFailed
	case "EXPIRED":
		return domain.StatusExpired
	default:
		return domain.StatusPending
	}
}

// deriveOrderCode parses numeric merchantOrderID or hashes into a positive safe integer for PayOS.
func deriveOrderCode(merchantOrderID, paymentID string) int64 {
	if n, err := strconv.ParseInt(merchantOrderID, 10, 64); err == nil && n > 0 {
		return n
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(merchantOrderID + ":" + paymentID))
	// Keep within JS MAX_SAFE_INTEGER (2^53 - 1) for PayOS compatibility
	code := int64(h.Sum64() % 9007199254740000)
	if code <= 0 {
		code = 1
	}
	return code
}
