package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CreditOwnerQueryer defines read-only credit owner scope operations.
type CreditOwnerQueryer interface {
	// GetCreditState returns the credit scope state of a credit owner without
	// locking it. Absence is reported as a resource-not-found error.
	GetCreditState(
		ctx context.Context,
		id model.CreditOwnerID,
	) (model.CreditOwnerCreditState, error)

	// GetCreditStateByCustomer returns the credit scope state of the legal
	// person that owns a customer profile.
	GetCreditStateByCustomer(
		ctx context.Context,
		customerID model.CustomerID,
	) (model.CreditOwnerCreditState, error)

	// CountOpenObligations counts open contracts, unpaid installments
	// (including future ones), unresolved payment attempts, committed
	// exposure, and unreleased checkout claims of a credit owner.
	CountOpenObligations(
		ctx context.Context,
		id model.CreditOwnerID,
	) (model.CreditOwnerObligations, error)
}

// CreditOwnerConnQueryer exposes credit owner operations on a connection.
type CreditOwnerConnQueryer interface {
	// CreditOwnerQueryer provides shared credit owner query operations.
	CreditOwnerQueryer
}

// CreditOwnerTxQueryer exposes transaction-scoped credit owner operations.
type CreditOwnerTxQueryer interface {
	// CreditOwnerQueryer provides shared credit owner query operations.
	CreditOwnerQueryer

	// LockCreditState locks the credit owner row (the scope and membership
	// fence) and returns its credit scope state.
	LockCreditState(
		ctx context.Context,
		id model.CreditOwnerID,
	) (model.CreditOwnerCreditState, error)

	// LockCreditStateByCustomer locks the credit owner of a customer profile
	// and returns its credit scope state.
	LockCreditStateByCustomer(
		ctx context.Context,
		customerID model.CustomerID,
	) (model.CreditOwnerCreditState, error)

	// SetCreditScope persists the credit owner's single valid scope and open
	// membership fence. A nil scope clears the explicit scope assignment and a
	// nil openMembershipID clears the fence.
	SetCreditScope(
		ctx context.Context,
		id model.CreditOwnerID,
		scope *model.CreditScope,
		openMembershipID *model.BusinessPartnerMembershipID,
	) error

	// ExpireCreditAccounts moves every active credit account of the owner to
	// expired at now and returns the accounts that changed. Exposure is never
	// rewritten: expired accounts block new commitments only.
	ExpireCreditAccounts(
		ctx context.Context,
		id model.CreditOwnerID,
		now time.Time,
	) ([]model.CreditAccount, error)
}

// CreditOwner persists the internal credit scope state of credit owners.
type CreditOwner interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) CreditOwnerConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) CreditOwnerTxQueryer
}
