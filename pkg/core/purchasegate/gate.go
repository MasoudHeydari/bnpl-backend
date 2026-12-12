package purchasegate

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Reason explains why purchases are not allowed. It is an internal, stable
// identifier. It must not be shown to customers verbatim because it would
// reveal credit scope and membership state; public summaries map it to the
// generic credit_usage_restricted reason.
type Reason string

const (
	// ReasonNone accompanies an allowed purchase.
	ReasonNone Reason = ""

	// ReasonMembershipPending blocks purchases until the membership is active.
	ReasonMembershipPending Reason = "membership_pending"

	// ReasonMembershipSuspended blocks purchases while the membership is suspended.
	ReasonMembershipSuspended Reason = "membership_suspended"

	// ReasonMembershipPendingTermination blocks purchases while termination drains.
	ReasonMembershipPendingTermination Reason = "membership_pending_termination"

	// ReasonScopeInconsistent blocks purchases when scope and membership state
	// disagree (for example an open active membership without an organizational
	// scope). The gate fails closed.
	ReasonScopeInconsistent Reason = "scope_inconsistent"
	// ReasonGuaranteeMissing reports an uncovered organizational account.
	ReasonGuaranteeMissing Reason = "guarantee_missing"
	// ReasonGuaranteeCapacity reports that the sponsor cannot honor its current commitment.
	ReasonGuaranteeCapacity Reason = "guarantee_capacity"
	// ReasonGuaranteeMembership reports an organizational membership or partner that cannot authorize credit.
	ReasonGuaranteeMembership Reason = "guarantee_membership_restricted"
)

// String returns the stable reason identifier.
func (r Reason) String() string { return string(r) }

// PublicReason is the customer-safe credit usage reason for a blocked
// purchase. It never discloses scope or membership state.
const PublicReason = "credit_usage_restricted"

// Assessment is the full scope-gate result for a credit owner.
type Assessment struct {
	// Allowed reports whether new purchases may start.
	Allowed bool

	// Reason explains a blocked purchase; it is ReasonNone when allowed.
	Reason Reason

	// OrganizationalCreditEnded reports that the owner left organizational
	// scope (membership terminated) and has no open membership. Credit that
	// expired with that membership is presented as not assigned.
	OrganizationalCreditEnded bool
}

// Decider is the purchase gate port consumed by use cases.
type Decider interface {
	// Assess returns the full scope-gate assessment for the credit owner.
	Assess(
		ctx context.Context,
		tx repo.Tx,
		creditOwnerID model.CreditOwnerID,
	) (Assessment, error)

	// PurchaseAllowed reports whether the credit owner may start new
	// purchases. When it is not allowed, the Reason explains why.
	PurchaseAllowed(
		ctx context.Context,
		tx repo.Tx,
		creditOwnerID model.CreditOwnerID,
	) (bool, Reason, error)

	// PurchaseAllowedOnConn is PurchaseAllowed for read-only paths that run on
	// a connection instead of a transaction.
	PurchaseAllowedOnConn(
		ctx context.Context,
		conn repo.Conn,
		creditOwnerID model.CreditOwnerID,
	) (bool, Reason, error)

	// PurchaseAllowedForCustomer is PurchaseAllowed for the legal person that
	// owns the customer profile.
	PurchaseAllowedForCustomer(
		ctx context.Context,
		tx repo.Tx,
		customerID model.CustomerID,
	) (bool, Reason, error)
}

// Gate is the repository-backed purchase gate.
type Gate struct {
	owners repo.CreditOwner
}

var _ Decider = (*Gate)(nil)

// New constructs the purchase gate.
func New(owners repo.CreditOwner) (*Gate, error) {
	const op = "purchasegate.New"

	if owners == nil {
		return nil, fmt.Errorf("%s: credit owner repository is required", op)
	}

	return &Gate{owners: owners}, nil
}

// PurchaseAllowed reports whether the credit owner may start new purchases.
//
// An owner without an open membership draws from personal credit and is
// allowed. An owner with an open membership is allowed only when the
// membership is active and the owner's scope is organizational. Every other
// combination is blocked, so a pending, suspended, or terminating membership
// also blocks personal credit and other partners.
func (g *Gate) PurchaseAllowed(
	ctx context.Context,
	tx repo.Tx,
	creditOwnerID model.CreditOwnerID,
) (bool, Reason, error) {
	const op = "purchasegate.Gate.PurchaseAllowed"

	if creditOwnerID.IsZero() {
		return false, ReasonScopeInconsistent, fmt.Errorf("%s: credit owner id is required", op)
	}

	ownerQ := g.owners.Tx(tx)

	// Lock the credit-owner row so Suspend/Terminate cannot race a concurrent
	// confirm, decision, or shared-credit enrollment under this transaction.
	state, err := ownerQ.LockCreditState(ctx, creditOwnerID)
	if err != nil {
		return false, ReasonScopeInconsistent, fmt.Errorf("%s: lock credit state: %w", op, err)
	}

	allowed, reason := Evaluate(state)

	return allowed, reason, nil
}

// Assess returns the full scope-gate assessment for the credit owner.
//
// Assess uses a non-locking read suitable for credit summaries. Write paths
// that start new credit must call PurchaseAllowed / PurchaseAllowedForCustomer
// so the credit-owner row is locked for the transaction.
func (g *Gate) Assess(
	ctx context.Context,
	tx repo.Tx,
	creditOwnerID model.CreditOwnerID,
) (Assessment, error) {
	const op = "purchasegate.Gate.Assess"

	if creditOwnerID.IsZero() {
		return Assessment{Reason: ReasonScopeInconsistent}, fmt.Errorf("%s: credit owner id is required", op)
	}

	ownerQ := g.owners.Tx(tx)

	state, err := ownerQ.GetCreditState(ctx, creditOwnerID)
	if err != nil {
		return Assessment{Reason: ReasonScopeInconsistent}, fmt.Errorf("%s: get credit state: %w", op, err)
	}

	allowed, reason := Evaluate(state)

	return Assessment{
		Allowed:                   allowed,
		Reason:                    reason,
		OrganizationalCreditEnded: OrganizationalCreditEnded(state),
	}, nil
}

// OrganizationalCreditEnded requires a completed scope transition. An
// explicit first-generation personal scope alone does not imply membership
// history.
func OrganizationalCreditEnded(state model.CreditOwnerCreditState) bool {
	return state.ScopeGeneration > 1 && !state.HasOpenMembership() &&
		state.ActiveScope != nil &&
		*state.ActiveScope == model.PersonalCreditScope
}

// PurchaseAllowedOnConn reports PurchaseAllowed on a connection (read-only).
func (g *Gate) PurchaseAllowedOnConn(
	ctx context.Context,
	conn repo.Conn,
	creditOwnerID model.CreditOwnerID,
) (bool, Reason, error) {
	const op = "purchasegate.Gate.PurchaseAllowedOnConn"

	if creditOwnerID.IsZero() {
		return false, ReasonScopeInconsistent, fmt.Errorf("%s: credit owner id is required", op)
	}

	ownerQ := g.owners.Conn(conn)

	state, err := ownerQ.GetCreditState(ctx, creditOwnerID)
	if err != nil {
		return false, ReasonScopeInconsistent, fmt.Errorf("%s: get credit state: %w", op, err)
	}

	allowed, reason := Evaluate(state)

	return allowed, reason, nil
}

// PurchaseAllowedForCustomer reports PurchaseAllowed for a customer's owner.
func (g *Gate) PurchaseAllowedForCustomer(
	ctx context.Context,
	tx repo.Tx,
	customerID model.CustomerID,
) (bool, Reason, error) {
	const op = "purchasegate.Gate.PurchaseAllowedForCustomer"

	if customerID.IsZero() {
		return false, ReasonScopeInconsistent, fmt.Errorf("%s: customer id is required", op)
	}

	ownerQ := g.owners.Tx(tx)

	state, err := ownerQ.LockCreditStateByCustomer(ctx, customerID)
	if err != nil {
		return false, ReasonScopeInconsistent, fmt.Errorf("%s: lock credit state: %w", op, err)
	}

	allowed, reason := Evaluate(state)

	return allowed, reason, nil
}

// Evaluate applies the purchase rules to a credit scope state. It is pure and
// fails closed on inconsistent state.
func Evaluate(state model.CreditOwnerCreditState) (bool, Reason) {
	if state.Validate() != nil {
		return false, ReasonScopeInconsistent
	}

	if !state.HasOpenMembership() {
		return true, ReasonNone
	}

	if state.OpenMembershipStatus == nil {
		return false, ReasonScopeInconsistent
	}

	switch *state.OpenMembershipStatus {
	case model.ActiveBusinessPartnerMembershipStatus:
		if !state.IsOrganizational() {
			return false, ReasonScopeInconsistent
		}

		return true, ReasonNone

	case model.PendingBusinessPartnerMembershipStatus:
		return false, ReasonMembershipPending

	case model.SuspendedBusinessPartnerMembershipStatus:
		return false, ReasonMembershipSuspended

	case model.PendingTerminationBusinessPartnerMembershipStatus:
		return false, ReasonMembershipPendingTermination

	default:
		return false, ReasonScopeInconsistent
	}
}

// BlockedError reports that new purchases are not allowed for a credit owner.
// It is the cause carried by the public conflict returned from guards, so
// callers can recover the internal Reason with errors.As.
type BlockedError struct {
	// Reason is the internal blocking reason.
	Reason Reason
}

// Error returns a diagnostic string for server-side logs only.
func (e *BlockedError) Error() string {
	return fmt.Sprintf("purchase not allowed: %s", e.Reason)
}

// NewBlockedError returns the public conflict used when purchases are blocked.
// Its message key and params never expose scope or membership state.
func NewBlockedError(reason Reason) error {
	params := cerr.MessageParams{
		"reason_code": model.CreditScopePurchaseBlockedDecisionReason,
	}

	return cerr.NewPublicWithParams(
		cerr.CodeConflict,
		"error.credit_purchase_not_allowed",
		params,
		&BlockedError{Reason: reason},
		cerr.Details{
			Fields: []string{},
			Violations: []cerr.Violation{
				{
					Code:          "CONFLICT",
					MessageKey:    "error.credit_purchase_not_allowed",
					MessageParams: params,
					Fields:        []string{},
				},
			},
		},
	)
}
