package domain

import "time"

// Payment is the core ledger aggregate persisted in PostgreSQL (`payments.transactions`).
type Payment struct {
	ID              string            `json:"id"`
	IdempotencyKey  string            `json:"idempotency_key"`
	RequestHash     string            `json:"-"`
	MerchantOrderID string            `json:"merchant_order_id"`
	Provider        string            `json:"provider"`
	ProviderTxID    string            `json:"provider_tx_id"`
	Amount          int64             `json:"amount"`
	Currency        string            `json:"currency"`
	Status          PaymentStatus     `json:"status"`
	Description     string            `json:"description,omitempty"`
	CheckoutURL     string            `json:"checkout_url,omitempty"`
	QRData          string            `json:"qr_data,omitempty"`
	CallbackURL     string            `json:"callback_url,omitempty"`
	ReturnURL       string            `json:"return_url,omitempty"`
	CancelURL       string            `json:"cancel_url,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
	FailureReason   string            `json:"failure_reason,omitempty"`
	ExpiresAt       *time.Time        `json:"expires_at,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

// CreatePaymentRequest is the unified inbound API payload for POST /api/v1/payments.
type CreatePaymentRequest struct {
	Provider        string            `json:"provider"`
	MerchantOrderID string            `json:"merchant_order_id"`
	Amount          int64             `json:"amount"`
	Currency        string            `json:"currency"`
	Description     string            `json:"description"`
	CallbackURL     string            `json:"callback_url"`
	ReturnURL       string            `json:"return_url"`
	CancelURL       string            `json:"cancel_url"`
	ClientIP        string            `json:"client_ip,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

// CreatePaymentInput is the enriched input passed to a PaymentProvider adapter.
type CreatePaymentInput struct {
	PaymentID       string
	MerchantOrderID string
	Amount          int64
	Currency        string
	Description     string
	ReturnURL       string
	CancelURL       string
	WebhookURL      string // Resolved from CALLBACK_BASE_URL + /api/v1/webhooks/{provider}
	ClientIP        string
	Metadata        map[string]string
}

// UnifiedPaymentResponse is returned by a PaymentProvider adapter after creating a session.
type UnifiedPaymentResponse struct {
	ProviderTxID string        `json:"provider_tx_id"`
	CheckoutURL  string        `json:"checkout_url,omitempty"`
	QRData       string        `json:"qr_data,omitempty"`
	Status       PaymentStatus `json:"status"`
	ExpiresAt    *time.Time    `json:"expires_at,omitempty"`
}

// UnifiedWebhookEvent is the normalized result of verifying a provider's raw webhook.
type UnifiedWebhookEvent struct {
	Provider        string        `json:"provider"`
	ProviderEventID string        `json:"provider_event_id"`
	ProviderTxID    string        `json:"provider_tx_id"`
	MerchantOrderID string        `json:"merchant_order_id,omitempty"`
	Status          PaymentStatus `json:"status"`
	Amount          int64         `json:"amount,omitempty"`
	Currency        string        `json:"currency,omitempty"`
	FailureReason   string        `json:"failure_reason,omitempty"`
	OccurredAt      time.Time     `json:"occurred_at"`
}

// DedupKey returns a deterministic idempotency key for the inbound webhook event.
// Uses provider_event_id when supplied by the PSP; otherwise falls back to (provider_tx_id, status).
func (e UnifiedWebhookEvent) DedupKey() string {
	if e.ProviderEventID != "" {
		return "evt:" + e.ProviderEventID
	}
	return "tx:" + e.ProviderTxID + ":" + string(e.Status)
}

// UnifiedStatus is returned by QueryTransaction when polling a PSP directly.
type UnifiedStatus struct {
	ProviderTxID  string        `json:"provider_tx_id"`
	Status        PaymentStatus `json:"status"`
	Amount        int64         `json:"amount,omitempty"`
	Currency      string        `json:"currency,omitempty"`
	FailureReason string        `json:"failure_reason,omitempty"`
}

// RefundInput is passed to PaymentProvider.Refund.
type RefundInput struct {
	PaymentID    string
	ProviderTxID string
	Amount       int64 // Minor units; 0 means full refund
	Currency     string
	Reason       string
}

// RefundResponse is returned by PaymentProvider.Refund.
type RefundResponse struct {
	ProviderRefundID string        `json:"provider_refund_id"`
	Status           PaymentStatus `json:"status"`
	Amount           int64         `json:"amount"`
}

// DownstreamWebhookPayload is the standardized JSON event forwarded to the caller's callback_url.
type DownstreamWebhookPayload struct {
	EventID         string            `json:"event_id"`
	EventType       string            `json:"event_type"`
	Timestamp       int64             `json:"timestamp"`
	PaymentID       string            `json:"payment_id"`
	MerchantOrderID string            `json:"merchant_order_id"`
	Provider        string            `json:"provider"`
	ProviderTxID    string            `json:"provider_tx_id"`
	Status          PaymentStatus     `json:"status"`
	Amount          int64             `json:"amount"`
	Currency        string            `json:"currency"`
	FailureReason   string            `json:"failure_reason,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

// WebhookDeliveryRecord tracks outbound forwarding attempts for observability.
type WebhookDeliveryRecord struct {
	EventID        string    `json:"event_id"`
	PaymentID      string    `json:"payment_id"`
	CallbackURL    string    `json:"callback_url"`
	Status         string    `json:"status"` // PENDING | DELIVERED | FAILED
	AttemptCount   int       `json:"attempt_count"`
	LastHTTPStatus int       `json:"last_http_status"`
	LastError      string    `json:"last_error,omitempty"`
	CreatedAt      time.Time `json:"created_at,omitempty"`
}

// ListPaymentsFilter filters transactions in the Admin Console.
type ListPaymentsFilter struct {
	Status   PaymentStatus
	Provider string
	Search   string
	Limit    int
	Offset   int
}

// TransactionStats aggregates ledger metrics for the Admin Console overview.
type TransactionStats struct {
	TotalCount       int64            `json:"total_count"`
	SucceededCount   int64            `json:"succeeded_count"`
	PendingCount     int64            `json:"pending_count"`
	FailedCount      int64            `json:"failed_count"`
	RefundedCount    int64            `json:"refunded_count"`
	VolumeByCurrency map[string]int64 `json:"volume_by_currency"`
}

// ProviderConfigRecord persists dynamic PSP credentials in `payments.provider_configs`.
type ProviderConfigRecord struct {
	Provider  string            `json:"provider"`
	Enabled   bool              `json:"enabled"`
	Config    map[string]string `json:"config"`
	UpdatedAt time.Time         `json:"updated_at"`
}
