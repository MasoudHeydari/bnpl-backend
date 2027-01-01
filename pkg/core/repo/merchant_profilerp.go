package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantProfileQueryer defines read-only merchant profile operations.
type MerchantProfileQueryer interface {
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
	// GetByIDs loads the exact requested identifiers in one read.
	GetByIDs(ctx context.Context, ids []model.MerchantProfileID) ([]model.MerchantProfile, error)

	// MerchantProfileQueryer provides shared merchant profile query operations.
	MerchantProfileQueryer
}

// MerchantProfileTxQueryer exposes transaction-scoped merchant profile operations.
type MerchantProfileTxQueryer interface {
	// MerchantProfileQueryer provides shared merchant profile query operations.
	MerchantProfileQueryer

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

	// ApplyReferenceProjection updates only Merchant-owned facts for a newer
	// version. A missing subject may be filled by matching same-version facts;
	// a known subject cannot be overwritten at the same version.
	ApplyReferenceProjection(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		contractingSubjectID *model.ExternalSubjectID,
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

// MerchantOnboardingProfileWriter creates a capability-free profile for a
// sealed Merchant draft. An existing profile is left unchanged.
type MerchantOnboardingProfileWriter interface {
	EnsurePendingOnboardingProfile(
		ctx context.Context,
		tx Tx,
		owner model.ExternalMerchantID,
		displayName string,
		at time.Time,
	) error
}

// MerchantParticipationStatusWriter updates only BNPL-owned participation state.
// The caller holds the merchant profile lock and records the Decision and receipt.
type MerchantParticipationStatusWriter interface {
	ChangeParticipationStatus(context.Context, Tx, model.MerchantProfileID, model.MerchantStatus, time.Time) (model.MerchantProfile, error)
}

// MerchantCommercialTermsWriter issues an active merchant profile's initial terms.
// The caller must lock the profile and record the checker Decision in the same transaction.
type MerchantCommercialTermsWriter interface {
	ProvisionInitialCommercialTerms(
		ctx context.Context,
		tx Tx,
		profileID model.MerchantProfileID,
		approvalID model.DecisionID,
		terms model.MerchantCommercialTerms,
		at time.Time,
	) (model.MerchantProfile, error)
}
