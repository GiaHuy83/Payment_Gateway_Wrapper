package domain

import "fmt"

// PaymentStatus represents a controlled state in the payment lifecycle.
type PaymentStatus string

const (
	StatusPending    PaymentStatus = "PENDING"
	StatusProcessing PaymentStatus = "PROCESSING"
	StatusSucceeded  PaymentStatus = "SUCCEEDED"
	StatusFailed     PaymentStatus = "FAILED"
	StatusExpired    PaymentStatus = "EXPIRED"
	StatusRefunded   PaymentStatus = "REFUNDED"
)

// allowedTransitions defines the strict directed state machine for payments.
// Terminal states (FAILED, EXPIRED, REFUNDED) have no outgoing transitions.
// SUCCEEDED can only transition to REFUNDED — never back to PENDING or FAILED.
var allowedTransitions = map[PaymentStatus]map[PaymentStatus]bool{
	StatusPending: {
		StatusProcessing: true,
		StatusSucceeded:  true,
		StatusFailed:     true,
		StatusExpired:    true,
	},
	StatusProcessing: {
		StatusSucceeded: true,
		StatusFailed:    true,
		StatusExpired:   true,
	},
	StatusSucceeded: {
		StatusRefunded: true,
	},
	StatusFailed:   {},
	StatusExpired:  {},
	StatusRefunded: {},
}

// IsValid returns true if s is one of the 6 defined PaymentStatus values.
func (s PaymentStatus) IsValid() bool {
	_, ok := allowedTransitions[s]
	return ok
}

// IsTerminal returns true if no further state transitions are possible.
func (s PaymentStatus) IsTerminal() bool {
	next, ok := allowedTransitions[s]
	return ok && len(next) == 0
}

// CanTransition returns true if transitioning from `from` to `to` is allowed.
// Same-state transitions return false; callers wanting idempotent no-ops should
// check `from == to` explicitly before calling ValidateTransition.
func CanTransition(from, to PaymentStatus) bool {
	next, ok := allowedTransitions[from]
	if !ok {
		return false
	}
	return next[to]
}

// ValidateTransition verifies whether moving from `from` to `to` is legal.
// Returns nil if valid, or a wrapped ErrInvalidTransition otherwise.
func ValidateTransition(from, to PaymentStatus) error {
	if !from.IsValid() || !to.IsValid() {
		return fmt.Errorf("%w: unknown status (%q -> %q)", ErrInvalidTransition, from, to)
	}
	if !CanTransition(from, to) {
		return fmt.Errorf("%w: cannot transition from %s to %s", ErrInvalidTransition, from, to)
	}
	return nil
}
