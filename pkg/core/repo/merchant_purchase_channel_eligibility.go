package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantPurchaseChannelEligibilityQueryer defines read-only merchant
// purchase channel eligibility operations.
type MerchantPurchaseChannelEligibilityQueryer interface {
	// GetByID returns the eligibility identified by id.
	GetByID(
		ctx context.Context,
		id model.MerchantPurchaseChannelEligibilityID,
	) (model.MerchantPurchaseChannelEligibility, error)

	// GetByMerchantAndChannel returns the eligibility of one merchant for one channel.
	GetByMerchantAndChannel(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		channel model.PurchaseChannel,
	) (model.MerchantPurchaseChannelEligibility, error)

	// ListByMerchantProfileID returns a merchant's eligibilities ordered by
	// created_at ASC, id ASC. A zero status keeps every status.
	//
	// An empty result is not an error.
	ListByMerchantProfileID(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		status model.EligibilityStatus,
	) ([]model.MerchantPurchaseChannelEligibility, error)
}

// MerchantPurchaseChannelEligibilityConnQueryer exposes merchant purchase
// channel eligibility operations on a connection.
type MerchantPurchaseChannelEligibilityConnQueryer interface {
	// MerchantPurchaseChannelEligibilityQueryer provides shared query operations.
	MerchantPurchaseChannelEligibilityQueryer
}

// MerchantPurchaseChannelEligibilityTxQueryer exposes transaction-scoped
// merchant purchase channel eligibility operations.
type MerchantPurchaseChannelEligibilityTxQueryer interface {
	// MerchantPurchaseChannelEligibilityQueryer provides shared query operations.
	MerchantPurchaseChannelEligibilityQueryer

	// Create stores a new eligibility inside the current transaction. A
	// duplicate (merchant, channel) pair is reported as a conflict.
	Create(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		channel model.PurchaseChannel,
		status model.EligibilityStatus,
		requestedAt time.Time,
	) (model.MerchantPurchaseChannelEligibility, error)

	// LockByMerchantAndChannel returns the eligibility and locks it for state changes.
	LockByMerchantAndChannel(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		channel model.PurchaseChannel,
	) (model.MerchantPurchaseChannelEligibility, error)

	// UpdateStatus changes the status, decision link, and decision time and
	// returns the updated row. A nil decidedAt clears the decision time, which
	// is used when a rejected or revoked eligibility is re-requested.
	UpdateStatus(
		ctx context.Context,
		id model.MerchantPurchaseChannelEligibilityID,
		status model.EligibilityStatus,
		lastDecisionID *model.DecisionID,
		decidedAt *time.Time,
		updatedAt time.Time,
	) (model.MerchantPurchaseChannelEligibility, error)
}

// MerchantPurchaseChannelEligibility persists merchant purchase channel eligibilities.
type MerchantPurchaseChannelEligibility interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) MerchantPurchaseChannelEligibilityConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) MerchantPurchaseChannelEligibilityTxQueryer
}
