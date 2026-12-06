package merchantsettlement

import (
	"context"
	"errors"
	"time"
)

// ErrNotSupported is returned when the FC settlement capability is disabled or
// not yet confirmed. Callers must fail closed and must not mark installments
// settled locally.
var ErrNotSupported = errors.New("merchant settlement: financial core capability not supported")

// ErrInFlight means a previous instruction is still unresolved.
var ErrInFlight = errors.New("merchant settlement: instruction in flight")

// ErrAlreadySucceeded means the idempotency key already settled successfully.
var ErrAlreadySucceeded = errors.New("merchant settlement: already succeeded")

// ExecuteInput starts or retries one settlement installment instruction.
type ExecuteInput struct {
	// IdempotencyKey is stable per settlement installment for all retries.
	IdempotencyKey string

	SourceType string
	SourceID   string
	// SourceVersion is optional optimistic concurrency for the BNPL source.
	SourceVersion *int64

	ExternalMerchantID string
	Currency           string

	// NetAmountMinor is the payout amount. Commission must already be removed;
	// FC must not subtract merchant_transaction_fee again.
	NetAmountMinor int64

	// MerchantEntitlementID correlates to the recognition that funded this net.
	MerchantEntitlementID string

	DueAt time.Time
}

// ExecuteResult is the immediate RPC outcome. Succeeded=false with empty
// failure does not mean terminal failure — reconcile via GetStatus.
type ExecuteResult struct {
	InstructionID          string
	AttemptID              string
	ReusedIdempotentResult bool
	Accepted               bool
}

// Status is the authoritative FC settlement state for one instruction.
type Status string

const (
	StatusUnknown    Status = "unknown"
	StatusAccepted   Status = "accepted"
	StatusSucceeded  Status = "succeeded"
	StatusFailed     Status = "failed"
	StatusCanceled   Status = "canceled"
)

// GetStatusInput looks up an instruction by FC id or BNPL idempotency key.
type GetStatusInput struct {
	InstructionID  string
	IdempotencyKey string
}

// GetStatusResult is the authoritative settlement outcome.
type GetStatusResult struct {
	InstructionID string
	AttemptID     string
	Status        Status
	FailureCode   string
	SettledAt     *time.Time
	NetAmountMinor int64
	Currency      string
}

// AdjustInput requests FC-side recovery/adjustment after refund overpayment.
type AdjustInput struct {
	IdempotencyKey        string
	SourceType            string
	SourceID              string
	ExternalMerchantID    string
	MerchantEntitlementID string
	Currency              string
	RecoverableAmountMinor int64
	ReasonCode            string
}

// AdjustResult acknowledges an adjustment instruction (not money moved yet).
type AdjustResult struct {
	AdjustmentID           string
	ReusedIdempotentResult bool
	Accepted               bool
}

// Client executes merchant settlement against Financial Core.
type Client interface {
	Execute(ctx context.Context, input ExecuteInput) (ExecuteResult, error)
	GetStatus(ctx context.Context, input GetStatusInput) (GetStatusResult, error)
	Adjust(ctx context.Context, input AdjustInput) (AdjustResult, error)
}
