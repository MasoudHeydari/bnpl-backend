package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantProfileQueryer defines read-only merchant profile operations.
//
// MerchantProductEligibilityQueryer is embedded because production adapters
// expose credit-product eligibility on the same merchant-profile queryer.
// Callers that need product authorization type-assert through this surface.
type MerchantProfileQueryer interface {
	MerchantProductEligibilityQueryer

	// GetByID returns the merchant profile identified by id.
	GetByID(
		ctx context.Context,
		id model.MerchantProfileID,
	) (model.MerchantProfile, error)

	// GetByMerchantID returns the BNPL profile for a merchant identity.
	GetByMerchantID(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
	) (model.MerchantProfile, error)
}

// MerchantProfileConnQueryer exposes merchant profile operations on a connection.
type MerchantProfileConnQueryer interface {
	// MerchantProfileQueryer provides shared merchant profile query operations.
	MerchantProfileQueryer
}

// MerchantProfileTxQueryer exposes transaction-scoped merchant profile operations.
type MerchantProfileTxQueryer interface {
	// MerchantProfileQueryer provides shared merchant profile query operations.
	MerchantProfileQueryer

	// MerchantProductEligibilityTxQueryer provides the authorization-scoped
	// credit product eligibility write used by merchant administration.
	MerchantProductEligibilityTxQueryer

	// Create stores a new merchant profile inside the current transaction.
	Create(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		displayName string,
		status model.MerchantStatus,
		fundingModels []model.FundingModel,
		settlementModels []model.SettlementModel,
		currencies []model.Currency,
		riskTier model.RiskTier,
		maxAmountMinor uint64,
		currency model.Currency,
		maxTenureMonths uint,
		jurisdiction model.Jurisdiction,
		createdAt time.Time,
		updatedAt time.Time,
	) (model.MerchantProfile, error)

	// LockByID returns the merchant profile and locks it for state changes.
	LockByID(
		ctx context.Context,
		id model.MerchantProfileID,
	) (model.MerchantProfile, error)

	// LockByMerchantID returns the merchant profile for merchantID and locks it
	// for state changes.
	LockByMerchantID(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
	) (model.MerchantProfile, error)

	// ApplyReferenceProjection updates display_name, commercial_status,
	// aggregate_version, and updated_at when aggregateVersion is strictly newer
	// than the stored version. It never writes the BNPL-owned status, funding,
	// settlement, risk, or limit fields. Older or equal versions are ignored
	// (no error). Returns false when no row was updated (missing profile or
	// stale version).
	ApplyReferenceProjection(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		displayName string,
		commercialStatus model.MerchantCommercialStatus,
		aggregateVersion int64,
		updatedAt time.Time,
	) (applied bool, err error)
}

// MerchantProfile persists BNPL-specific merchant profile records.
type MerchantProfile interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) MerchantProfileConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) MerchantProfileTxQueryer
}
