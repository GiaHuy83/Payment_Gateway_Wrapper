package domain

import "errors"

var (
	// ErrInvalidInput indicates a malformed or incomplete client request.
	ErrInvalidInput = errors.New("invalid input")
	// ErrUnauthorized indicates missing or invalid X-API-Key authentication.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrPaymentNotFound indicates no payment exists with the given identifier.
	ErrPaymentNotFound = errors.New("payment not found")
	// ErrProviderNotFound indicates the requested PSP is not registered or enabled.
	ErrProviderNotFound = errors.New("payment provider not found")
	// ErrIdempotencyConflict indicates an Idempotency-Key was reused with a different request payload.
	ErrIdempotencyConflict = errors.New("idempotency key conflict: request payload differs")
	// ErrInvalidTransition indicates a forbidden payment state machine transition.
	ErrInvalidTransition = errors.New("invalid payment status transition")
	// ErrInvalidSignature indicates failed cryptographic webhook signature verification.
	ErrInvalidSignature = errors.New("invalid webhook signature")
	// ErrDuplicateWebhook indicates an inbound webhook event was already processed.
	ErrDuplicateWebhook = errors.New("duplicate webhook event")
	// ErrRefundNotSupported indicates the PSP adapter does not support programmatic refunds.
	ErrRefundNotSupported = errors.New("refund not supported by provider")
	// ErrProviderFailure indicates an upstream PSP API error.
	ErrProviderFailure = errors.New("upstream payment provider error")
)
