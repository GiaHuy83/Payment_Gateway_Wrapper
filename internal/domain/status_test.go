package domain

import (
	"errors"
	"testing"
)

func TestStateMachineTransitions(t *testing.T) {
	tests := []struct {
		name  string
		from  PaymentStatus
		to    PaymentStatus
		valid bool
	}{
		// Allowed transitions
		{"PENDING -> PROCESSING", StatusPending, StatusProcessing, true},
		{"PENDING -> SUCCEEDED", StatusPending, StatusSucceeded, true},
		{"PENDING -> FAILED", StatusPending, StatusFailed, true},
		{"PENDING -> EXPIRED", StatusPending, StatusExpired, true},
		{"PROCESSING -> SUCCEEDED", StatusProcessing, StatusSucceeded, true},
		{"PROCESSING -> FAILED", StatusProcessing, StatusFailed, true},
		{"PROCESSING -> EXPIRED", StatusProcessing, StatusExpired, true},
		{"SUCCEEDED -> REFUNDED", StatusSucceeded, StatusRefunded, true},

		// Forbidden transitions (out-of-order webhooks & terminal states)
		{"SUCCEEDED -> PENDING (forbidden)", StatusSucceeded, StatusPending, false},
		{"SUCCEEDED -> PROCESSING (forbidden)", StatusSucceeded, StatusProcessing, false},
		{"SUCCEEDED -> FAILED (forbidden)", StatusSucceeded, StatusFailed, false},
		{"SUCCEEDED -> EXPIRED (forbidden)", StatusSucceeded, StatusExpired, false},
		{"FAILED -> SUCCEEDED (forbidden)", StatusFailed, StatusSucceeded, false},
		{"FAILED -> PENDING (forbidden)", StatusFailed, StatusPending, false},
		{"EXPIRED -> SUCCEEDED (forbidden)", StatusExpired, StatusSucceeded, false},
		{"REFUNDED -> SUCCEEDED (forbidden)", StatusRefunded, StatusSucceeded, false},
		{"PENDING -> REFUNDED (forbidden)", StatusPending, StatusRefunded, false},
		{"UNKNOWN -> SUCCEEDED (forbidden)", PaymentStatus("UNKNOWN"), StatusSucceeded, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := CanTransition(tc.from, tc.to)
			if got != tc.valid {
				t.Fatalf("CanTransition(%s, %s) = %v, want %v", tc.from, tc.to, got, tc.valid)
			}
			err := ValidateTransition(tc.from, tc.to)
			if tc.valid && err != nil {
				t.Fatalf("ValidateTransition(%s, %s) unexpected error: %v", tc.from, tc.to, err)
			}
			if !tc.valid && !errors.Is(err, ErrInvalidTransition) {
				t.Fatalf("ValidateTransition(%s, %s) err = %v, want ErrInvalidTransition", tc.from, tc.to, err)
			}
		})
	}
}

func TestIsTerminal(t *testing.T) {
	if StatusPending.IsTerminal() || StatusProcessing.IsTerminal() || StatusSucceeded.IsTerminal() {
		t.Fatal("PENDING, PROCESSING, and SUCCEEDED must not be terminal")
	}
	if !StatusFailed.IsTerminal() || !StatusExpired.IsTerminal() || !StatusRefunded.IsTerminal() {
		t.Fatal("FAILED, EXPIRED, and REFUNDED must be terminal")
	}
}
