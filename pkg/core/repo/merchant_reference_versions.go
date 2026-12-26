package repo

import (
	"context"
	"errors"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ErrMerchantReferenceConflict identifies contradictory aggregate identity or event evidence.
var ErrMerchantReferenceConflict = errors.New("merchant reference aggregate conflict")

// ErrStaleMerchantReference means a reference is older than durable local knowledge.
var ErrStaleMerchantReference = errors.New("stale merchant reference")

// MerchantReferenceVersion is an observation of exactly one aggregate. OutletID
// and RequestID identify their respective aggregates; both are zero for Merchant.
// Participation is keyed by Merchant because the contract permits exactly one
// BNPL request per merchant. A lifecycle observation additionally binds its request ID.
type MerchantReferenceVersion struct {
	MerchantID           model.ExternalMerchantID
	OutletID             model.ExternalOutletID
	RequestID            model.MerchantParticipationRequestID
	Participation        bool
	Version              int64
	EventFingerprint     string
	ReferenceFingerprint string
}

// MerchantReferenceVersionTxQueryer records monotonic knowledge independently of
// projections. Observe locks the aggregate until commit and returns its current floor.
// A lower observation never lowers the floor. Same-version conflicting events or
// conflicting ownership are rejected.
type MerchantReferenceVersionTxQueryer interface {
	// OfficialMerchantFloor reads the official Merchant RPC floor in the caller's snapshot.
	// Nil means no official Merchant observation exists; event and outlet counters do not apply.
	OfficialMerchantFloor(ctx context.Context, merchantID model.ExternalMerchantID) (*int64, error)
	Observe(ctx context.Context, observation MerchantReferenceVersion) (int64, error)
	// ClaimDueSync leases one existing account for independent Reference reconciliation.
	ClaimDueSync(ctx context.Context, now time.Time, leaseUntil time.Time) (model.ExternalMerchantID, error)
}

// MerchantReferenceVersions persists reference knowledge even before a BNPL account exists.
type MerchantReferenceVersions interface {
	Tx(Tx) MerchantReferenceVersionTxQueryer
}
