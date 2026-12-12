package purchasegate

import (
	"context"
	"errors"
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
// Organizational owners then fail closed without an effective guarantee.
// Replays of already-created decisions and contracts never reach the guard.
type Guard struct {
	gate       Decider
	inner      UsageGuard
	owners     repo.CreditOwner
	profiles   repo.CustomerProfile
	guarantees CheckoutOrganizationalGuarantee
}

// NewGuard constructs a Guard.
func NewGuard(
	gate Decider,
	inner UsageGuard,
	owners repo.CreditOwner,
	profiles repo.CustomerProfile,
	guarantees CheckoutOrganizationalGuarantee,
) (*Guard, error) {
	const op = "purchasegate.NewGuard"

	if gate == nil {
		return nil, fmt.Errorf("%s: purchase gate is required", op)
	}

	if inner == nil {
		return nil, fmt.Errorf("%s: inner usage guard is required", op)
	}

	if owners == nil {
		return nil, fmt.Errorf("%s: credit owner repository is required", op)
	}

	if profiles == nil {
		return nil, fmt.Errorf("%s: customer profile repository is required", op)
	}

	if guarantees == nil {
		return nil, fmt.Errorf("%s: organizational guarantee is required", op)
	}

	return &Guard{
		gate:       gate,
		inner:      inner,
		owners:     owners,
		profiles:   profiles,
		guarantees: guarantees,
	}, nil
}

// LockCreditOwnerForCheckout delegates to the wrapped guard.
func (g *Guard) LockCreditOwnerForCheckout(
	ctx context.Context,
	tx repo.Tx,
	externalSubjectID model.ExternalSubjectID,
) error {
	if err := g.inner.LockCreditOwnerForCheckout(ctx, tx, externalSubjectID); err != nil {
		return err
	}

	profilesQ := g.profiles.Tx(tx)
	profile, err := profilesQ.GetByExternalSubjectID(ctx, externalSubjectID)
	if err != nil {
		return err
	}

	return g.guarantees.FenceForOwner(ctx, tx, profile.CreditOwnerID)
}

// AssertNewCreditAllowed fails with a purchase-blocked conflict when the
// owner's scope does not allow purchases, then requires an effective
// organizational guarantee when the owner draws org credit, then applies the
// wrapped guard.
func (g *Guard) AssertNewCreditAllowed(
	ctx context.Context,
	tx repo.Tx,
	customerID model.CustomerID,
	currency model.Currency,
	now time.Time,
) error {
	const op = "purchasegate.Guard.AssertNewCreditAllowed"

	// Revalidation also uses this entry point without the external subject
	// probe. Keep the owner lock before any self-contained guard read.
	ownersQ := g.owners.Tx(tx)
	state, err := ownersQ.LockCreditStateByCustomer(ctx, customerID)
	if err != nil {
		return fmt.Errorf("%s: fence credit owner state: %w", op, err)
	}

	allowed, reason, err := g.gate.PurchaseAllowedForCustomer(ctx, tx, customerID)
	if err != nil {
		return fmt.Errorf("%s: purchase gate: %w", op, err)
	}

	if !allowed {
		return NewBlockedError(reason)
	}

	if state.IsOrganizational() {
		err = g.guarantees.AssertForOwner(
			ctx,
			tx,
			state.CreditOwnerID,
			currency,
			now,
		)
		if err != nil {
			return checkoutGuaranteeRestriction(op, err)
		}
	}

	return g.inner.AssertNewCreditAllowed(ctx, tx, customerID, now)
}

// AssessNewCreditForCheckout reads the same scope, guarantee capacity, and
// collections gates as origination without acquiring an owner or account
// lock. It is advisory and must not authorize a new commitment on its own.
func (g *Guard) AssessNewCreditForCheckout(
	ctx context.Context,
	tx repo.Tx,
	customer model.CustomerProfile,
	currency model.Currency,
	now time.Time,
) error {
	const op = "purchasegate.Guard.AssessNewCreditForCheckout"

	assessment, err := g.gate.Assess(ctx, tx, customer.CreditOwnerID)
	if err != nil {
		return fmt.Errorf("%s: assess credit scope: %w", op, err)
	}

	if !assessment.Allowed {
		return NewBlockedError(assessment.Reason)
	}

	err = g.guarantees.ReadForOwner(ctx, tx, customer.CreditOwnerID, currency, now)
	if err != nil {
		return checkoutGuaranteeRestriction(op, err)
	}

	// The inner check is a read-only evaluation; its write callers take the
	// separate owner fence before calling it.
	return g.inner.AssertNewCreditAllowed(ctx, tx, customer.ID, now)
}

func checkoutGuaranteeRestriction(op string, err error) error {
	switch {
	case errors.Is(err, ErrGuaranteeRequired):
		return NewBlockedError(ReasonGuaranteeMissing)

	case errors.Is(err, ErrGuaranteeCapacityExceeded):
		return NewBlockedError(ReasonGuaranteeCapacity)

	case errors.Is(err, ErrGuaranteeMembershipRestricted):
		return NewBlockedError(ReasonGuaranteeMembership)

	default:
		return fmt.Errorf("%s: organizational guarantee: %w", op, err)
	}
}

// GuaranteeEvidenceResolver freezes the legally effective guarantee after
// AssertNewCreditAllowed. It uses the same transaction and fences.
type GuaranteeEvidenceResolver interface {
	ResolveGuaranteeForCheckout(context.Context, repo.Tx, model.CustomerID, model.Currency, time.Time) (*model.AgreementID, error)
}

// CheckoutOrganizationalGuarantee checks capacity and returns governing
// evidence through the same caller-owned checkout transaction.
type CheckoutOrganizationalGuarantee interface {
	OrganizationalGuarantee

	ResolveForOwner(context.Context, repo.Tx, model.CreditOwnerID, model.Currency) (*model.AgreementID, error)
}

var _ GuaranteeEvidenceResolver = (*Guard)(nil)

// ResolveGuaranteeForCheckout returns nil for personal credit; absence of a
// configured organizational resolver is a failure, never a personal fallback.
func (g *Guard) ResolveGuaranteeForCheckout(
	ctx context.Context,
	tx repo.Tx,
	customerID model.CustomerID,
	currency model.Currency,
	_ time.Time,
) (*model.AgreementID, error) {
	ownersQ := g.owners.Tx(tx)
	state, err := ownersQ.LockCreditStateByCustomer(ctx, customerID)
	if err != nil || !state.IsOrganizational() {
		return nil, err
	}

	id, err := g.guarantees.ResolveForOwner(ctx, tx, state.CreditOwnerID, currency)
	switch {
	case errors.Is(err, ErrGuaranteeRequired):
		return nil, NewBlockedError(ReasonGuaranteeMissing)

	case errors.Is(err, ErrGuaranteeCapacityExceeded):
		return nil, NewBlockedError(ReasonGuaranteeCapacity)

	case errors.Is(err, ErrGuaranteeMembershipRestricted):
		return nil, NewBlockedError(ReasonGuaranteeMembership)

	case err != nil:
		return nil, err

	case id == nil || id.IsZero():
		return nil, NewBlockedError(ReasonGuaranteeMissing)

	default:
		return id, nil
	}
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
