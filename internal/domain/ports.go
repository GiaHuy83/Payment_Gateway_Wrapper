package domain

import (
	"context"
	"net/http"
)

// PaymentProvider is the Hexagonal Port that every PSP adapter must implement.
// Adding a new provider only requires implementing this interface and registering it
// in ProviderRegistry — zero changes to core service or HTTP logic.
type PaymentProvider interface {
	// Name returns the canonical lowercase provider identifier (e.g. "mock", "payos", "vnpay", "stripe").
	Name() string
	// CreatePayment initializes a payment session with the upstream PSP.
	CreatePayment(ctx context.Context, req CreatePaymentInput) (*UnifiedPaymentResponse, error)
	// VerifyWebhook validates cryptographic signatures over the exact raw request body
	// and normalizes the PSP payload into a UnifiedWebhookEvent.
	VerifyWebhook(ctx context.Context, headers http.Header, rawBody []byte) (*UnifiedWebhookEvent, error)
	// QueryTransaction polls the PSP for the latest authoritative status of a transaction.
	QueryTransaction(ctx context.Context, providerTxID string) (*UnifiedStatus, error)
	// Refund initiates a full or partial refund for a succeeded transaction.
	Refund(ctx context.Context, req RefundInput) (*RefundResponse, error)
}

// PaymentRepository is the persistence Port backed by Supabase PostgreSQL (payments schema)
// or an in-memory store for unit tests.
type PaymentRepository interface {
	// Ping checks database connectivity for /health.
	Ping(ctx context.Context) error
	// GetByID retrieves a payment by its internal payment ID.
	GetByID(ctx context.Context, id string) (*Payment, error)
	// GetByIdempotencyKey retrieves a payment created with the given Idempotency-Key.
	GetByIdempotencyKey(ctx context.Context, key string) (*Payment, error)
	// GetByProviderTxID retrieves a payment by (provider, provider_tx_id).
	GetByProviderTxID(ctx context.Context, provider, providerTxID string) (*Payment, error)
	// Create inserts a new payment record. Returns ErrIdempotencyConflict if the key already exists.
	Create(ctx context.Context, payment *Payment) error
	// UpdateStatus atomically transitions a payment's status after validating the state machine.
	// Returns the updated payment and a boolean indicating whether the status actually changed.
	UpdateStatus(ctx context.Context, id string, newStatus PaymentStatus, failureReason string) (*Payment, bool, error)
	// ApplyWebhookEvent atomically deduplicates an inbound webhook event and applies
	// the state machine transition inside a single database transaction.
	// Returns (updatedPayment, statusChanged, error).
	// Returns ErrDuplicateWebhook if the event was already processed.
	ApplyWebhookEvent(ctx context.Context, event UnifiedWebhookEvent, rawPayload string) (*Payment, bool, error)
	// RecordWebhookDelivery persists the final outcome of an outbound webhook forwarding attempt.
	RecordWebhookDelivery(ctx context.Context, rec WebhookDeliveryRecord) error
	// ListPayments returns transactions matching filter ordered by created_at DESC.
	ListPayments(ctx context.Context, filter ListPaymentsFilter) ([]*Payment, int64, error)
	// GetTransactionStats returns aggregate transaction counts and succeeded volume.
	GetTransactionStats(ctx context.Context) (*TransactionStats, error)
	// ListWebhookDeliveries returns outbound forwarding attempts for a payment.
	ListWebhookDeliveries(ctx context.Context, paymentID string) ([]WebhookDeliveryRecord, error)
	// ListProviderConfigs returns all persisted PSP configurations.
	ListProviderConfigs(ctx context.Context) ([]ProviderConfigRecord, error)
	// GetProviderConfig returns the persisted configuration for a single PSP.
	GetProviderConfig(ctx context.Context, provider string) (*ProviderConfigRecord, error)
	// UpsertProviderConfig inserts or updates a PSP's configuration.
	UpsertProviderConfig(ctx context.Context, rec ProviderConfigRecord) error
}

// WebhookForwarder asynchronously delivers HMAC-SHA256 signed standardized webhook events
// to a caller's callback_url with exponential backoff retry.
type WebhookForwarder interface {
	Enqueue(callbackURL string, payload DownstreamWebhookPayload)
}
