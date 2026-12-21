package forwarder

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"payment-gateway/internal/domain"
)

const SignatureHeader = "X-Payment-Signature"

// Forwarder asynchronously delivers HMAC-SHA256 signed standardized webhook events
// to downstream caller callback URLs using exponential backoff retries.
type Forwarder struct {
	signingSecret string
	maxRetries    int
	baseDelay     time.Duration
	httpClient    *http.Client
	repo          domain.PaymentRepository
	logger        *slog.Logger
	wg            sync.WaitGroup
}

// New creates a new downstream WebhookForwarder.
func New(
	signingSecret string,
	maxRetries int,
	baseDelay time.Duration,
	httpClient *http.Client,
	repo domain.PaymentRepository,
	logger *slog.Logger,
) *Forwarder {
	if maxRetries <= 0 {
		maxRetries = 5
	}
	if baseDelay <= 0 {
		baseDelay = 500 * time.Millisecond
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 8 * time.Second}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Forwarder{
		signingSecret: signingSecret,
		maxRetries:    maxRetries,
		baseDelay:     baseDelay,
		httpClient:    httpClient,
		repo:          repo,
		logger:        logger,
	}
}

// SignPayload produces the X-Payment-Signature header value: `t=<unix>,v1=<hmac-sha256-hex>`
// computed over `<unix>.<rawBody>`.
func SignPayload(secret string, timestamp int64, rawBody []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(rawBody)
	return fmt.Sprintf("t=%d,v1=%s", timestamp, hex.EncodeToString(mac.Sum(nil)))
}

// VerifySignature validates an X-Payment-Signature header produced by SignPayload.
func VerifySignature(secret, header string, rawBody []byte) bool {
	var ts int64
	var sig string
	for _, part := range strings.Split(header, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "t":
			if parsed, err := strconv.ParseInt(kv[1], 10, 64); err == nil {
				ts = parsed
			}
		case "v1":
			sig = kv[1]
		}
	}
	if ts == 0 || sig == "" {
		return false
	}
	expectedHeader := SignPayload(secret, ts, rawBody)
	expectedSig := strings.TrimPrefix(expectedHeader, fmt.Sprintf("t=%d,v1=", ts))
	return hmac.Equal([]byte(strings.ToLower(sig)), []byte(expectedSig))
}

// Enqueue dispatches the webhook asynchronously in a background goroutine.
func (f *Forwarder) Enqueue(callbackURL string, payload domain.DownstreamWebhookPayload) {
	if strings.TrimSpace(callbackURL) == "" {
		return
	}
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		f.deliverWithRetry(context.Background(), callbackURL, payload)
	}()
}

// Wait blocks until all in-flight asynchronous webhook deliveries finish (for graceful shutdown & tests).
func (f *Forwarder) Wait() {
	f.wg.Wait()
}

func (f *Forwarder) deliverWithRetry(ctx context.Context, callbackURL string, payload domain.DownstreamWebhookPayload) {
	rawBody, err := json.Marshal(payload)
	if err != nil {
		f.logger.Error("failed to marshal downstream webhook payload", "payment_id", payload.PaymentID, "err", err)
		return
	}

	var lastStatus int
	var lastErr string
	delivered := false

	for attempt := 1; attempt <= f.maxRetries; attempt++ {
		if attempt > 1 {
			delay := f.baseDelay * time.Duration(1<<(attempt-2)) // exponential backoff: 1x, 2x, 4x, 8x...
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}

		ts := time.Now().UTC().Unix()
		sig := SignPayload(f.signingSecret, ts, rawBody)

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, callbackURL, bytes.NewReader(rawBody))
		if err != nil {
			lastErr = err.Error()
			break
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "PaymentGateway-Webhook/1.0")
		req.Header.Set(SignatureHeader, sig)
		req.Header.Set("X-Payment-Event-ID", payload.EventID)

		resp, err := f.httpClient.Do(req)
		if err != nil {
			lastErr = err.Error()
			f.logger.Warn("downstream webhook delivery error",
				"payment_id", payload.PaymentID,
				"callback_url", callbackURL,
				"attempt", attempt,
				"err", err,
			)
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()

		lastStatus = resp.StatusCode
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			delivered = true
			lastErr = ""
			f.logger.Info("downstream webhook delivered",
				"payment_id", payload.PaymentID,
				"event_id", payload.EventID,
				"attempt", attempt,
				"status", resp.StatusCode,
			)
			f.recordDelivery(ctx, domain.WebhookDeliveryRecord{
				EventID:        payload.EventID,
				PaymentID:      payload.PaymentID,
				CallbackURL:    callbackURL,
				Status:         "DELIVERED",
				AttemptCount:   attempt,
				LastHTTPStatus: lastStatus,
			})
			return
		}

		lastErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
		f.logger.Warn("downstream webhook non-2xx response",
			"payment_id", payload.PaymentID,
			"callback_url", callbackURL,
			"attempt", attempt,
			"status", resp.StatusCode,
		)
	}

	if !delivered {
		f.logger.Error("downstream webhook permanently failed after retries",
			"payment_id", payload.PaymentID,
			"callback_url", callbackURL,
			"max_retries", f.maxRetries,
			"last_status", lastStatus,
			"last_error", lastErr,
		)
		f.recordDelivery(ctx, domain.WebhookDeliveryRecord{
			EventID:        payload.EventID,
			PaymentID:      payload.PaymentID,
			CallbackURL:    callbackURL,
			Status:         "FAILED",
			AttemptCount:   f.maxRetries,
			LastHTTPStatus: lastStatus,
			LastError:      lastErr,
		})
	}
}

func (f *Forwarder) recordDelivery(ctx context.Context, rec domain.WebhookDeliveryRecord) {
	if f.repo == nil {
		return
	}
	if err := f.repo.RecordWebhookDelivery(ctx, rec); err != nil {
		f.logger.Warn("failed to record webhook delivery audit", "event_id", rec.EventID, "err", err)
	}
}
