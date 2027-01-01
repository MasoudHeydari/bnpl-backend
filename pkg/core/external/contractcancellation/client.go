package contractcancellation

import (
	"context"
	"errors"
	"fmt"
)

// ErrNotSupported indicates the configured adapter cannot perform a real
// Financial Core cancellation request. Callers must not treat this as success.
var ErrNotSupported = errors.New("contract cancellation financial request is not supported")

var (
	// ErrReceiptNotFound means the exact receipt was not returned by Get, not rollback.
	ErrReceiptNotFound = errors.New("financing cancellation receipt not found")
	// ErrRetryableFailure marks a transport-neutral failure that is safe to
	// retry with the same idempotency identity.
	ErrRetryableFailure = errors.New("contract cancellation retryable failure")

	// ErrPermanentFailure marks a definitive failure for which repeating the
	// same request is not expected to succeed.
	ErrPermanentFailure = errors.New("contract cancellation permanent failure")

	// ErrAmbiguousFailure marks a failure where the external outcome cannot be
	// determined safely and explicit reconciliation is required.
	ErrAmbiguousFailure = errors.New("contract cancellation ambiguous failure")
)

// Retryable wraps err with transport-neutral retry semantics. Adapters should
// use this for timeouts, temporary unavailability, and equivalent failures
// when replaying the same idempotent request is safe.
func Retryable(err error) error {
	const op = "contractcancellation.Retryable"

	if err == nil {
		return nil
	}

	return fmt.Errorf("%s: %w: %w", op, ErrRetryableFailure, err)
}

// Permanent wraps err with transport-neutral permanent-failure semantics.
func Permanent(err error) error {
	const op = "contractcancellation.Permanent"

	if err == nil {
		return nil
	}

	return fmt.Errorf("%s: %w: %w", op, ErrPermanentFailure, err)
}

// Ambiguous wraps err when the external outcome cannot be determined safely.
func Ambiguous(err error) error {
	const op = "contractcancellation.Ambiguous"

	if err == nil {
		return nil
	}

	return fmt.Errorf("%s: %w: %w", op, ErrAmbiguousFailure, err)
}

// Client is the typed FC financing-cancellation command and exact receipt lookup.
type Client interface {
	ApplyFinancingCancellation(context.Context, FinancingCancellationCommand) (FinancingCancellationReceipt, error)
	GetFinancingCancellationStatus(context.Context, FinancingCancellationCommand) (FinancingCancellationReceipt, error)
}
