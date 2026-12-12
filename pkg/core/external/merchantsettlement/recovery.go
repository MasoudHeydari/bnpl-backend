package merchantsettlement

import (
	"context"
	"time"
)

// RecoveryStatusClient observes an adjustment without sending a second recovery.
type RecoveryStatusClient interface {
	GetRecoveryStatus(context.Context, GetRecoveryStatusInput) (GetRecoveryStatusResult, error)
}

// GetRecoveryStatusInput identifies the original adjustment without issuing a new command.
type GetRecoveryStatusInput struct {
	IdempotencyKey string
	AdjustmentID   string
}

// GetRecoveryStatusResult carries the Financial Core outcome and the fields that bind it to its original instruction.
type GetRecoveryStatusResult struct {
	Status                 Status
	AdjustmentID           string
	IdempotencyKey         string
	SourceType             string
	SourceID               string
	ExternalMerchantID     string
	MerchantEntitlementID  string
	Currency               string
	RecoverableAmountMinor int64
	ResultRef              string
	OccurredAt             time.Time
	// DefinitivelyNotRecovered must be backed by the provider's terminal
	// no-movement contract for the exact key, including protection against a
	// delayed original request. A failed or canceled label is not sufficient.
	DefinitivelyNotRecovered bool
}

// UnavailableRecoveryStatus is used until Financial Core confirms an
// authoritative recovery-result interface. It never synthesizes a result.
type UnavailableRecoveryStatus struct{}

// GetRecoveryStatus reports that authoritative recovery lookup is not available.
func (UnavailableRecoveryStatus) GetRecoveryStatus(context.Context, GetRecoveryStatusInput) (GetRecoveryStatusResult, error) {
	return GetRecoveryStatusResult{}, ErrNotSupported
}
