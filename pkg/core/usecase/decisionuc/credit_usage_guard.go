package decisionuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// NewCreditUsageGuard fail-closes new financing when collections (or other)
// restrictions prohibit new credit usage. Lock the legal person before the
// customer profile row; then check restrictions before a new financing
// Decision can approve.
type NewCreditUsageGuard interface {
	purchasegate.GuaranteeEvidenceResolver

	AssessNewCreditForCheckout(
		ctx context.Context,
		tx repo.Tx,
		customer model.CustomerProfile,
		currency model.Currency,
		now time.Time,
	) error

	LockCreditOwnerForCheckout(
		ctx context.Context,
		tx repo.Tx,
		externalSubjectID model.ExternalSubjectID,
	) error

	AssertNewCreditAllowed(
		ctx context.Context,
		tx repo.Tx,
		customerID model.CustomerID,
		currency model.Currency,
		now time.Time,
	) error
}

// AllowAllNewCreditUsage is a no-op guard for tests that do not exercise
// collections restrictions.
type AllowAllNewCreditUsage struct{}

// LockCreditOwnerForCheckout is a no-op for isolated decision tests.
func (AllowAllNewCreditUsage) LockCreditOwnerForCheckout(
	context.Context,
	repo.Tx,
	model.ExternalSubjectID,
) error {
	return nil
}

// AssertNewCreditAllowed always allows new credit usage.
func (AllowAllNewCreditUsage) AssertNewCreditAllowed(
	context.Context,
	repo.Tx,
	model.CustomerID,
	model.Currency,
	time.Time,
) error {
	return nil
}

// ResolveGuaranteeForCheckout models a personal account in isolated tests.
func (AllowAllNewCreditUsage) ResolveGuaranteeForCheckout(
	context.Context,
	repo.Tx,
	model.CustomerID,
	model.Currency,
	time.Time,
) (*model.AgreementID, error) {
	return nil, nil
}

// AssessNewCreditForCheckout allows advisory reads in isolated tests.
func (AllowAllNewCreditUsage) AssessNewCreditForCheckout(
	context.Context,
	repo.Tx,
	model.CustomerProfile,
	model.Currency,
	time.Time,
) error {
	return nil
}
