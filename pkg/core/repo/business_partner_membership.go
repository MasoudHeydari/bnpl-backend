package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// BusinessPartnerMembershipQueryer defines read-only membership operations.
type BusinessPartnerMembershipQueryer interface {
	// GetByID returns the membership identified by id without locking it.
	// Absence is reported as a resource-not-found error.
	GetByID(
		ctx context.Context,
		id model.BusinessPartnerMembershipID,
	) (model.BusinessPartnerMembership, error)

	// ListByPartner returns memberships of a business partner ordered by
	// creation time then id, bounded by limit. An empty result is not an error.
	ListByPartner(
		ctx context.Context,
		businessPartnerID model.BusinessPartnerID,
		limit uint,
	) ([]model.BusinessPartnerMembership, error)
}

// BusinessPartnerMembershipConnQueryer exposes membership operations on a connection.
type BusinessPartnerMembershipConnQueryer interface {
	// BusinessPartnerMembershipQueryer provides shared membership query operations.
	BusinessPartnerMembershipQueryer
}

// BusinessPartnerMembershipTxQueryer exposes transaction-scoped membership operations.
type BusinessPartnerMembershipTxQueryer interface {
	// BusinessPartnerMembershipQueryer provides shared membership query operations.
	BusinessPartnerMembershipQueryer

	// LockByID returns the membership identified by id and locks it for state
	// changes. Absence is reported as a resource-not-found error.
	LockByID(
		ctx context.Context,
		id model.BusinessPartnerMembershipID,
	) (model.BusinessPartnerMembership, error)

	// LockOpenByCreditOwner returns the credit owner's open membership
	// (pending, active, suspended, or pending_termination) and locks it.
	// Absence is reported as a resource-not-found error.
	LockOpenByCreditOwner(
		ctx context.Context,
		creditOwnerID model.CreditOwnerID,
	) (model.BusinessPartnerMembership, error)

	// InsertEligibility binds the exact approved Decision to one owner and partner.
	InsertEligibility(ctx context.Context, decisionID model.DecisionID, partner model.BusinessPartnerID, owner model.CreditOwnerID) error

	// GetEligibility reads the immutable binding and its optional consumption.
	GetEligibility(ctx context.Context, decisionID model.DecisionID) (model.BusinessPartnerMembershipEligibility, error)

	// Insert stores a new membership. A second open membership for the same
	// credit owner is reported as a conflict.
	Insert(
		ctx context.Context,
		businessPartnerID model.BusinessPartnerID,
		creditOwnerID model.CreditOwnerID,
		status model.BusinessPartnerMembershipStatus,
		eligibilityDecisionID model.DecisionID,
		lastDecisionID *model.DecisionID,
		createdAt time.Time,
		updatedAt time.Time,
	) (model.BusinessPartnerMembership, error)

	// UpdateStatus moves a membership to status, stamping the matching
	// lifecycle timestamp (suspended_at, termination_requested_at,
	// terminated_at) with at. A nil lastDecisionID keeps the stored decision.
	UpdateStatus(
		ctx context.Context,
		id model.BusinessPartnerMembershipID,
		status model.BusinessPartnerMembershipStatus,
		lastDecisionID *model.DecisionID,
		at time.Time,
	) (model.BusinessPartnerMembership, error)
}

// BusinessPartnerMembership persists business partner membership records.
type BusinessPartnerMembership interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) BusinessPartnerMembershipConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) BusinessPartnerMembershipTxQueryer
}
