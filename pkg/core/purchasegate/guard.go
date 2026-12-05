package purchasegate

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UsageGuard is the existing new-credit-usage guard contract implemented by
// the collections use case. UsageGuard wraps it so checkout decisions and
// contract creation also honor the credit scope purchase gate.
type UsageGuard interface {
	// LockCreditOwnerForCheckout serializes checkout on the legal person.
	LockCreditOwnerForCheckout(
		ctx context.Context,
		tx repo.Tx,
		externalSubjectID model.ExternalSubjectID,
	) error

	// AssertNewCreditAllowed fails with a conflict when new credit is restricted.
	AssertNewCreditAllowed(
		ctx context.Context,
		tx repo.Tx,
		customerID model.CustomerID,
		now time.Time,
	) error
}

// Guard composes the purchase gate with the collections new-credit guard. The
// scope gate runs first so a blocked scope is reported with its own reason.
// Replays of already-created decisions and contracts never reach the guard.
type Guard struct {
	gate  Decider
	inner UsageGuard
}

// NewGuard constructs a Guard.
func NewGuard(gate Decider, inner UsageGuard) (*Guard, error) {
	const op = "purchasegate.NewGuard"

	if gate == nil {
		return nil, fmt.Errorf("%s: purchase gate is required", op)
	}

	if inner == nil {
		return nil, fmt.Errorf("%s: inner usage guard is required", op)
	}

	return &Guard{gate: gate, inner: inner}, nil
}

// LockCreditOwnerForCheckout delegates to the wrapped guard.
func (g *Guard) LockCreditOwnerForCheckout(
	ctx context.Context,
	tx repo.Tx,
	externalSubjectID model.ExternalSubjectID,
) error {
	return g.inner.LockCreditOwnerForCheckout(ctx, tx, externalSubjectID)
}

// AssertNewCreditAllowed fails with a purchase-blocked conflict when the
// owner's scope does not allow purchases, then applies the wrapped guard.
func (g *Guard) AssertNewCreditAllowed(
	ctx context.Context,
	tx repo.Tx,
	customerID model.CustomerID,
	now time.Time,
) error {
	const op = "purchasegate.Guard.AssertNewCreditAllowed"

	allowed, reason, err := g.gate.PurchaseAllowedForCustomer(ctx, tx, customerID)
	if err != nil {
		return fmt.Errorf("%s: purchase gate: %w", op, err)
	}

	if !allowed {
		return NewBlockedError(reason)
	}

	return g.inner.AssertNewCreditAllowed(ctx, tx, customerID, now)
}

// AllowAll is a purchase gate that always allows purchases. It is intended for
// isolated unit tests that do not exercise credit scope.
type AllowAll struct{}

var _ Decider = AllowAll{}

// Assess always allows the purchase.
func (AllowAll) Assess(
	context.Context,
	repo.Tx,
	model.CreditOwnerID,
) (Assessment, error) {
	return Assessment{Allowed: true}, nil
}

// PurchaseAllowed always allows the purchase.
func (AllowAll) PurchaseAllowed(
	context.Context,
	repo.Tx,
	model.CreditOwnerID,
) (bool, Reason, error) {
	return true, ReasonNone, nil
}

// PurchaseAllowedOnConn always allows the purchase.
func (AllowAll) PurchaseAllowedOnConn(
	context.Context,
	repo.Conn,
	model.CreditOwnerID,
) (bool, Reason, error) {
	return true, ReasonNone, nil
}

// PurchaseAllowedForCustomer always allows the purchase.
func (AllowAll) PurchaseAllowedForCustomer(
	context.Context,
	repo.Tx,
	model.CustomerID,
) (bool, Reason, error) {
	return true, ReasonNone, nil
}
