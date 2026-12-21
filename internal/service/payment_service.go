package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"payment-gateway/internal/adapter/provider"
	"payment-gateway/internal/domain"
)

// PaymentService orchestrates payment creation, strict idempotency, state machine
// enforcement, provider webhook verification, status sync, and downstream forwarding.
type PaymentService struct {
	repo            domain.PaymentRepository
	registry        *provider.Registry
	forwarder       domain.WebhookForwarder
	callbackBaseURL string
	logger          *slog.Logger
}

// NewPaymentService constructs a PaymentService with its Hexagonal ports.
func NewPaymentService(
	repo domain.PaymentRepository,
	registry *provider.Registry,
	forwarder domain.WebhookForwarder,
	callbackBaseURL string,
	logger *slog.Logger,
) *PaymentService {
	if logger == nil {
		logger = slog.Default()
	}
	return &PaymentService{
		repo:            repo,
		registry:        registry,
		forwarder:       forwarder,
		callbackBaseURL: strings.TrimRight(callbackBaseURL, "/"),
		logger:          logger,
	}
}

// HealthCheck checks repository connectivity and returns active provider names.
func (s *PaymentService) HealthCheck(ctx context.Context) error {
	return s.repo.Ping(ctx)
}

// CreatePayment enforces strict Idempotency-Key semantics, resolves the target PSP via
// ProviderRegistry, initiates the upstream payment session, and persists the ledger record.
func (s *PaymentService) CreatePayment(ctx context.Context, idempotencyKey string, req domain.CreatePaymentRequest) (*domain.Payment, bool, error) {
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if idempotencyKey == "" {
		return nil, false, fmt.Errorf("%w: Idempotency-Key header is required", domain.ErrInvalidInput)
	}
	if err := validateCreateRequest(&req); err != nil {
		return nil, false, err
	}

	reqHash := hashCreateRequest(req)

	// 1. Check idempotency ledger BEFORE calling any external PSP
	existing, err := s.repo.GetByIdempotencyKey(ctx, idempotencyKey)
	if err == nil {
		if existing.RequestHash != reqHash {
			return nil, false, domain.ErrIdempotencyConflict
		}
		return existing, true, nil // Replayed idempotent response
	}
	if !errors.Is(err, domain.ErrPaymentNotFound) {
		return nil, false, err
	}

	// 2. Resolve provider adapter dynamically
	psp, err := s.registry.Get(req.Provider)
	if err != nil {
		return nil, false, err
	}

	paymentID := "pay_" + randomHex(12)
	webhookURL := fmt.Sprintf("%s/api/v1/webhooks/%s", s.callbackBaseURL, psp.Name())

	// 3. Call upstream PSP
	resp, err := psp.CreatePayment(ctx, domain.CreatePaymentInput{
		PaymentID:       paymentID,
		MerchantOrderID: req.MerchantOrderID,
		Amount:          req.Amount,
		Currency:        req.Currency,
		Description:     req.Description,
		ReturnURL:       req.ReturnURL,
		CancelURL:       req.CancelURL,
		WebhookURL:      webhookURL,
		ClientIP:        req.ClientIP,
		Metadata:        req.Metadata,
	})
	if err != nil {
		return nil, false, err
	}

	status := resp.Status
	if !status.IsValid() {
		status = domain.StatusPending
	}

	now := time.Now().UTC()
	payment := &domain.Payment{
		ID:              paymentID,
		IdempotencyKey:  idempotencyKey,
		RequestHash:     reqHash,
		MerchantOrderID: req.MerchantOrderID,
		Provider:        psp.Name(),
		ProviderTxID:    resp.ProviderTxID,
		Amount:          req.Amount,
		Currency:        req.Currency,
		Status:          status,
		Description:     req.Description,
		CheckoutURL:     resp.CheckoutURL,
		QRData:          resp.QRData,
		CallbackURL:     req.CallbackURL,
		ReturnURL:       req.ReturnURL,
		CancelURL:       req.CancelURL,
		Metadata:        req.Metadata,
		ExpiresAt:       resp.ExpiresAt,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	// 4. Persist with DB unique constraint protection against concurrent duplicate requests
	if err := s.repo.Create(ctx, payment); err != nil {
		if errors.Is(err, domain.ErrIdempotencyConflict) {
			raceWinner, getErr := s.repo.GetByIdempotencyKey(ctx, idempotencyKey)
			if getErr == nil {
				if raceWinner.RequestHash != reqHash {
					return nil, false, domain.ErrIdempotencyConflict
				}
				return raceWinner, true, nil
			}
		}
		return nil, false, err
	}

	return payment, false, nil
}

// GetPayment retrieves a payment by ID. If syncWithProvider is true and the payment is
// not yet in a terminal state, it polls the PSP's QueryTransaction API, updates the
// ledger via the State Machine, and forwards a downstream webhook if state changed.
func (s *PaymentService) GetPayment(ctx context.Context, id string, syncWithProvider bool) (*domain.Payment, error) {
	payment, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !syncWithProvider || payment.Status.IsTerminal() {
		return payment, nil
	}

	psp, err := s.registry.Get(payment.Provider)
	if err != nil {
		return nil, err
	}

	remote, err := psp.QueryTransaction(ctx, payment.ProviderTxID)
	if err != nil {
		return nil, err
	}
	if !remote.Status.IsValid() || remote.Status == payment.Status {
		return payment, nil
	}

	updated, changed, err := s.repo.UpdateStatus(ctx, payment.ID, remote.Status, remote.FailureReason)
	if err != nil {
		// If upstream returned a stale/out-of-order status rejected by the state machine,
		// return the authoritative local ledger state rather than failing the GET.
		if errors.Is(err, domain.ErrInvalidTransition) {
			s.logger.Warn("ignoring invalid transition during provider sync",
				"payment_id", payment.ID,
				"current_status", payment.Status,
				"remote_status", remote.Status,
			)
			return payment, nil
		}
		return nil, err
	}
	if changed {
		s.enqueueDownstream(updated)
	}
	return updated, nil
}

// ProcessWebhook verifies the raw inbound PSP webhook cryptographically, atomically
// deduplicates and transitions the payment state, and asynchronously forwards a signed
// standardized event to the caller's callback_url.
func (s *PaymentService) ProcessWebhook(ctx context.Context, providerName string, headers http.Header, rawBody []byte) (*domain.Payment, error) {
	psp, err := s.registry.Get(providerName)
	if err != nil {
		return nil, err
	}

	event, err := psp.VerifyWebhook(ctx, headers, rawBody)
	if err != nil {
		return nil, err
	}

	payment, changed, err := s.repo.ApplyWebhookEvent(ctx, *event, string(rawBody))
	if err != nil {
		if errors.Is(err, domain.ErrDuplicateWebhook) {
			s.logger.Info("duplicate inbound webhook ignored",
				"provider", event.Provider,
				"dedup_key", event.DedupKey(),
			)
			return payment, nil
		}
		return nil, err
	}

	if changed {
		s.enqueueDownstream(payment)
	}
	return payment, nil
}

// RefundPayment validates the SUCCEEDED -> REFUNDED transition, invokes the PSP's Refund API,
// persists the updated status, and forwards a downstream webhook.
func (s *PaymentService) RefundPayment(ctx context.Context, paymentID string, amount int64, reason string) (*domain.Payment, error) {
	payment, err := s.repo.GetByID(ctx, paymentID)
	if err != nil {
		return nil, err
	}
	if err := domain.ValidateTransition(payment.Status, domain.StatusRefunded); err != nil {
		return nil, err
	}

	psp, err := s.registry.Get(payment.Provider)
	if err != nil {
		return nil, err
	}

	refundAmt := amount
	if refundAmt <= 0 {
		refundAmt = payment.Amount
	}

	if _, err := psp.Refund(ctx, domain.RefundInput{
		PaymentID:    payment.ID,
		ProviderTxID: payment.ProviderTxID,
		Amount:       refundAmt,
		Currency:     payment.Currency,
		Reason:       reason,
	}); err != nil {
		return nil, err
	}

	updated, changed, err := s.repo.UpdateStatus(ctx, payment.ID, domain.StatusRefunded, reason)
	if err != nil {
		return nil, err
	}
	if changed {
		s.enqueueDownstream(updated)
	}
	return updated, nil
}

func (s *PaymentService) enqueueDownstream(p *domain.Payment) {
	if s.forwarder == nil || p == nil || strings.TrimSpace(p.CallbackURL) == "" {
		return
	}
	payload := domain.DownstreamWebhookPayload{
		EventID:         "evt_" + randomHex(12),
		EventType:       "payment." + strings.ToLower(string(p.Status)),
		Timestamp:       time.Now().UTC().Unix(),
		PaymentID:       p.ID,
		MerchantOrderID: p.MerchantOrderID,
		Provider:        p.Provider,
		ProviderTxID:    p.ProviderTxID,
		Status:          p.Status,
		Amount:          p.Amount,
		Currency:        p.Currency,
		FailureReason:   p.FailureReason,
		Metadata:        p.Metadata,
	}
	s.forwarder.Enqueue(p.CallbackURL, payload)
}

func validateCreateRequest(req *domain.CreatePaymentRequest) error {
	req.Provider = strings.ToLower(strings.TrimSpace(req.Provider))
	req.MerchantOrderID = strings.TrimSpace(req.MerchantOrderID)
	req.Currency = strings.ToUpper(strings.TrimSpace(req.Currency))

	if req.Provider == "" {
		return fmt.Errorf("%w: provider is required", domain.ErrInvalidInput)
	}
	if req.MerchantOrderID == "" {
		return fmt.Errorf("%w: merchant_order_id is required", domain.ErrInvalidInput)
	}
	if req.Amount <= 0 {
		return fmt.Errorf("%w: amount must be greater than zero", domain.ErrInvalidInput)
	}
	if len(req.Currency) != 3 {
		return fmt.Errorf("%w: currency must be a 3-letter ISO-4217 code", domain.ErrInvalidInput)
	}
	return nil
}

func hashCreateRequest(req domain.CreatePaymentRequest) string {
	// Normalize into canonical JSON (Go's json.Marshal sorts map keys deterministically).
	b, _ := json.Marshal(req)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func randomHex(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
