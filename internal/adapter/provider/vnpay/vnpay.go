package vnpay

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"payment-gateway/internal/domain"
)

// Config holds VNPay merchant credentials and endpoints.
type Config struct {
	PaymentURL string
	APIURL     string
	TmnCode    string
	HashSecret string
}

// Adapter implements domain.PaymentProvider for VNPay (Vietnam Payment Gateway).
type Adapter struct {
	cfg Config
}

// New creates a VNPay adapter.
func New(cfg Config) *Adapter {
	if cfg.PaymentURL == "" {
		cfg.PaymentURL = "https://sandbox.vnpayment.vn/paymentv2/vpcpay.html"
	}
	return &Adapter{cfg: cfg}
}

func (a *Adapter) Name() string {
	return "vnpay"
}

// CreatePayment builds a signed VNPay v2.1.0 hosted checkout URL (HMAC-SHA512).
func (a *Adapter) CreatePayment(_ context.Context, req domain.CreatePaymentInput) (*domain.UnifiedPaymentResponse, error) {
	loc := time.FixedZone("Asia/Ho_Chi_Minh", 7*3600)
	now := time.Now().In(loc)
	expires := now.Add(15 * time.Minute)

	clientIP := req.ClientIP
	if clientIP == "" {
		clientIP = "127.0.0.1"
	}
	orderInfo := req.Description
	if orderInfo == "" {
		orderInfo = "Payment for order " + req.MerchantOrderID
	}

	// VNPay expects amount multiplied by 100 (e.g., 10000 VND -> 1000000).
	params := map[string]string{
		"vnp_Version":    "2.1.0",
		"vnp_Command":    "pay",
		"vnp_TmnCode":    a.cfg.TmnCode,
		"vnp_Amount":     strconv.FormatInt(req.Amount*100, 10),
		"vnp_CurrCode":   strings.ToUpper(req.Currency),
		"vnp_TxnRef":     req.PaymentID,
		"vnp_OrderInfo":  orderInfo,
		"vnp_OrderType":  "other",
		"vnp_Locale":     "vn",
		"vnp_ReturnUrl":  req.ReturnURL,
		"vnp_IpAddr":     clientIP,
		"vnp_CreateDate": now.Format("20060102150405"),
		"vnp_ExpireDate": expires.Format("20060102150405"),
	}

	query, secureHash := SignParams(a.cfg.HashSecret, params)
	checkoutURL := fmt.Sprintf("%s?%s&vnp_SecureHash=%s", a.cfg.PaymentURL, query, secureHash)

	expiresUTC := expires.UTC()
	return &domain.UnifiedPaymentResponse{
		ProviderTxID: req.PaymentID,
		CheckoutURL:  checkoutURL,
		Status:       domain.StatusPending,
		ExpiresAt:    &expiresUTC,
	}, nil
}

// VerifyWebhook verifies a VNPay IPN callback (accepts URL-encoded form/query body).
func (a *Adapter) VerifyWebhook(_ context.Context, _ http.Header, rawBody []byte) (*domain.UnifiedWebhookEvent, error) {
	values, err := url.ParseQuery(strings.TrimSpace(string(rawBody)))
	if err != nil {
		return nil, fmt.Errorf("%w: invalid vnpay IPN payload: %v", domain.ErrInvalidInput, err)
	}

	receivedHash := values.Get("vnp_SecureHash")
	if receivedHash == "" {
		return nil, fmt.Errorf("%w: missing vnp_SecureHash", domain.ErrInvalidSignature)
	}

	params := make(map[string]string, len(values))
	for k, v := range values {
		if len(v) > 1 {
			return nil, fmt.Errorf("%w: duplicate parameter %q in vnpay IPN", domain.ErrInvalidSignature, k)
		}
		if k == "vnp_SecureHash" || k == "vnp_SecureHashType" {
			continue
		}
		if len(v) == 1 && v[0] != "" {
			params[k] = v[0]
		}
	}

	_, expectedHash := SignParams(a.cfg.HashSecret, params)
	if !hmac.Equal([]byte(strings.ToLower(receivedHash)), []byte(strings.ToLower(expectedHash))) {
		return nil, fmt.Errorf("%w: vnpay HMAC-SHA512 mismatch", domain.ErrInvalidSignature)
	}

	txnRef := values.Get("vnp_TxnRef")
	if txnRef == "" {
		return nil, fmt.Errorf("%w: missing vnp_TxnRef", domain.ErrInvalidInput)
	}

	var amount int64
	if rawAmt, err := strconv.ParseInt(values.Get("vnp_Amount"), 10, 64); err == nil {
		amount = rawAmt / 100
	}

	respCode := values.Get("vnp_ResponseCode")
	txStatus := values.Get("vnp_TransactionStatus")

	status := domain.StatusFailed
	failureReason := "vnp_ResponseCode=" + respCode
	if respCode == "00" && (txStatus == "" || txStatus == "00") {
		status = domain.StatusSucceeded
		failureReason = ""
	}

	return &domain.UnifiedWebhookEvent{
		Provider:        a.Name(),
		ProviderEventID: values.Get("vnp_TransactionNo"),
		ProviderTxID:    txnRef,
		Status:          status,
		Amount:          amount,
		Currency:        "VND",
		FailureReason:   failureReason,
		OccurredAt:      time.Now().UTC(),
	}, nil
}

// QueryTransaction is a stub for VNPay QueryDR (requires merchant-specific IP whitelisting).
func (a *Adapter) QueryTransaction(_ context.Context, providerTxID string) (*domain.UnifiedStatus, error) {
	return &domain.UnifiedStatus{
		ProviderTxID: providerTxID,
		Status:       domain.StatusPending,
	}, nil
}

// Refund is not enabled by default on VNPay without merchant-level QueryDR/Refund whitelisting.
func (a *Adapter) Refund(_ context.Context, _ domain.RefundInput) (*domain.RefundResponse, error) {
	return nil, domain.ErrRefundNotSupported
}

// SignParams builds the canonical sorted URL-encoded query string and its HMAC-SHA512 hex digest.
func SignParams(hashSecret string, params map[string]string) (string, string) {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if v != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(params[k]))
	}
	canonical := strings.Join(parts, "&")

	mac := hmac.New(sha512.New, []byte(hashSecret))
	mac.Write([]byte(canonical))
	return canonical, hex.EncodeToString(mac.Sum(nil))
}
