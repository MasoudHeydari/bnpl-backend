package repo

import (
	"context"
	"errors"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ErrStaleProgressClaim indicates Finish lost the lease to a newer claim.
// Callers must treat it as an expected concurrency outcome, not a hard failure.
var ErrStaleProgressClaim = errors.New("merchant progress delivery claim is stale")

// MerchantParticipationQueryer reads durable participation commands.
type MerchantParticipationQueryer interface {
	Get(context.Context, model.MerchantParticipationRequestID) (model.MerchantParticipation, error)

	// CountBlockedWithPendingSuccessors counts blocked deliveries that stall at
	// least one later pending report for the same request.
	CountBlockedWithPendingSuccessors(context.Context) (int64, error)
}

// MerchantParticipationTxQueryer writes commands and leases callback deliveries.
type MerchantParticipationTxQueryer interface {
	MerchantParticipationQueryer
	Insert(context.Context, model.MerchantParticipation, string, time.Time) error
	SupersedeIncomplete(context.Context, model.MerchantParticipationRequestID, int64, time.Time) error
	ClaimDue(context.Context, time.Time, time.Time) (model.MerchantParticipation, error)
	Finish(context.Context, MerchantProgressDeliveryResult) error

	// RequeueBlocked returns one blocked delivery to pending for a controlled
	// operator recovery attempt. Event identity, payload fields, declaration
	// revision, and owner version are preserved. Attempt count resets so the
	// recovered report receives a fresh retry budget without infinite automatic
	// retries of permanent failures. LockVersion advances to invalidate old claims.
	RequeueBlocked(
		context.Context,
		model.MerchantParticipationRequestID,
		int64,
		time.Time,
		string,
	) error
}

// MerchantProgressDeliveryResult is conditional on the claimed lock version.
type MerchantProgressDeliveryResult struct {
	RequestID     model.MerchantParticipationRequestID
	OwnerVersion  int64
	LockVersion   int64
	Status        string
	Reason        string
	NextAttemptAt time.Time
	Now           time.Time
}

// MerchantParticipation persists participation and independently tracks callback delivery.
type MerchantParticipation interface {
	Conn(Conn) MerchantParticipationQueryer
	Tx(Tx) MerchantParticipationTxQueryer
}
