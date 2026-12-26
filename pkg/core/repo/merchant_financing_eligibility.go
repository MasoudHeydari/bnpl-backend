package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantFinancingEligibilityQueryer defines read-only merchant financing
// eligibility operations.
type MerchantFinancingEligibilityQueryer interface {
	// GetByID returns the eligibility identified by id.
	GetByID(
		ctx context.Context,
		id model.MerchantFinancingEligibilityID,
	) (model.MerchantFinancingEligibility, error)

	// GetByMerchantAndPlanVersion returns the eligibility of one merchant for one exact published version.
	GetByMerchantAndPlanVersion(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		financingPlanID model.FinancingPlanID,
		versionID model.FinancingPlanVersionID,
	) (model.MerchantFinancingEligibility, error)

	// ListByMerchantProfileID returns a merchant's eligibilities ordered by
	// created_at ASC, id ASC. A zero status keeps every status.
	//
	// An empty result is not an error.
	ListByMerchantProfileID(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		status model.EligibilityStatus,
	) ([]model.MerchantFinancingEligibility, error)
}

// MerchantFinancingEligibilityConnQueryer exposes merchant financing
// eligibility operations on a connection.
type MerchantFinancingEligibilityConnQueryer interface {
	// MerchantFinancingEligibilityQueryer provides shared query operations.
	MerchantFinancingEligibilityQueryer
}

// MerchantFinancingEligibilityTxQueryer exposes transaction-scoped merchant
// financing eligibility operations.
type MerchantFinancingEligibilityTxQueryer interface {
	// MerchantFinancingEligibilityQueryer provides shared query operations.
	MerchantFinancingEligibilityQueryer

	// Create stores a new eligibility inside the current transaction. A
	// duplicate (merchant, plan, version) tuple is reported as a conflict.
	Create(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		financingPlanID model.FinancingPlanID,
		versionID model.FinancingPlanVersionID,
		status model.EligibilityStatus,
		requestedAt time.Time,
	) (model.MerchantFinancingEligibility, error)

	// LockByMerchantAndPlanVersion returns the eligibility and locks it for state changes.
	LockByMerchantAndPlanVersion(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		financingPlanID model.FinancingPlanID,
		versionID model.FinancingPlanVersionID,
	) (model.MerchantFinancingEligibility, error)

	// UpdateStatus changes the status, decision link, and decision time and
	// returns the updated row. A nil decidedAt clears the decision time, which
	// is used when a rejected or revoked eligibility is re-requested.
	UpdateStatus(
		ctx context.Context,
		id model.MerchantFinancingEligibilityID,
		status model.EligibilityStatus,
		lastDecisionID *model.DecisionID,
		decidedAt *time.Time,
		updatedAt time.Time,
	) (model.MerchantFinancingEligibility, error)
}

// MerchantFinancingEligibility persists merchant financing plan eligibilities.
type MerchantFinancingEligibility interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) MerchantFinancingEligibilityConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) MerchantFinancingEligibilityTxQueryer
}
