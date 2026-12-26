package agreementuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ purchasegate.OrganizationalGuarantee = (*OwnerCapacityChecker)(nil)

// OwnerCapacityChecker uses the caller transaction, including membership
// attribution, guarantee snapshot and the origination mutation.
type OwnerCapacityChecker struct {
	owners      repo.CreditOwner
	memberships repo.BusinessPartnerMembership
	guarantees  *GuaranteeValidator
}

// NewOwnerCapacityChecker wires owner state, membership and guarantee persistence.
func NewOwnerCapacityChecker(owners repo.CreditOwner, memberships repo.BusinessPartnerMembership, guarantees *GuaranteeValidator) (*OwnerCapacityChecker, error) {
	const op = "agreementuc.NewOwnerCapacityChecker"

	if owners == nil {
		return nil, fmt.Errorf("%s: credit owner repository is required", op)
	}

	if memberships == nil {
		return nil, fmt.Errorf("%s: business partner membership repository is required", op)
	}

	if guarantees == nil {
		return nil, fmt.Errorf("%s: guarantee validator is required", op)
	}

	return &OwnerCapacityChecker{
		owners:      owners,
		memberships: memberships,
		guarantees:  guarantees,
	}, nil
}

// FenceForOwner acquires the common sponsor fence for the owner.
func (c *OwnerCapacityChecker) FenceForOwner(ctx context.Context, tx repo.Tx, owner model.CreditOwnerID) error {
	_, err := c.membership(
		ctx,
		tx,
		owner,
		true,
		false,
	)
	return err
}

// ResolveForOwner returns the accepted legal instrument for a new
// organizational obligation. It is called alongside the capacity gate under
// the same owner + partner fence, not during historical repayment.
func (c *OwnerCapacityChecker) ResolveForOwner(ctx context.Context, tx repo.Tx, owner model.CreditOwnerID, currency model.Currency) (*model.AgreementID, error) {
	m, err := c.membership(
		ctx,
		tx,
		owner,
		true,
		true,
	)
	if err != nil || m == nil {
		return nil, err
	}

	agreement, err := c.guarantees.effectiveGuarantee(
		ctx,
		tx,
		m.BusinessPartnerID,
		currency,
		c.guarantees.clock.Now(),
	)
	if err != nil {
		return nil, err
	}

	return &agreement.ID, nil
}

// AssertForOwner verifies current sponsored commitment against its ceiling.
func (c *OwnerCapacityChecker) AssertForOwner(
	ctx context.Context,
	tx repo.Tx,
	owner model.CreditOwnerID,
	currency model.Currency,
	at time.Time,
) error {
	return c.check(
		ctx,
		tx,
		owner,
		currency,
		at,
		true,
		nil,
	)
}

// ReadForOwner checks coverage in a caller-supplied read snapshot.
func (c *OwnerCapacityChecker) ReadForOwner(
	ctx context.Context,
	tx repo.Tx,
	owner model.CreditOwnerID,
	currency model.Currency,
	at time.Time,
) error {
	return c.check(
		ctx,
		tx,
		owner,
		currency,
		at,
		false,
		nil,
	)
}

// AssertForLimit verifies a proposed limit against the remaining capacity.
func (c *OwnerCapacityChecker) AssertForLimit(
	ctx context.Context,
	tx repo.Tx,
	owner model.CreditOwnerID,
	currency model.Currency,
	prior model.CreditAccountID,
	limit uint64,
	at time.Time,
) error {
	return c.check(
		ctx,
		tx,
		owner,
		currency,
		at,
		true,
		&limitChange{previousID: prior, amount: limit},
	)
}

func (c *OwnerCapacityChecker) check(
	ctx context.Context,
	tx repo.Tx,
	owner model.CreditOwnerID,
	currency model.Currency,
	at time.Time,
	lock bool,
	change *limitChange,
) error {
	m, err := c.membership(
		ctx,
		tx,
		owner,
		lock,
		true,
	)
	if err != nil || m == nil {
		return err
	}

	if lock {
		// Waiting for another member's transaction must not grandfather an
		// agreement that expired before we acquired the governing fence.
		at = c.guarantees.clock.Now()
	}

	_, err = c.guarantees.capacityTx(
		ctx,
		tx,
		m.BusinessPartnerID,
		currency,
		at,
		change,
	)
	return err
}

func (c *OwnerCapacityChecker) membership(
	ctx context.Context,
	tx repo.Tx,
	owner model.CreditOwnerID,
	lock,
	requireActive bool,
) (*model.BusinessPartnerMembership, error) {
	const op = "agreementuc.OwnerCapacityChecker.membership"

	ownerQ := c.owners.Tx(tx)
	var state model.CreditOwnerCreditState
	var err error
	if lock {
		state, err = ownerQ.LockCreditState(ctx, owner)
	} else {
		state, err = ownerQ.GetCreditState(ctx, owner)
	}

	if err != nil || !state.IsOrganizational() {
		return nil, err
	}

	if !state.HasOpenMembership() {
		return nil, fmt.Errorf("%s: organizational owner has no open membership", op)
	}

	membershipsQ := c.memberships.Tx(tx)
	m, err := membershipsQ.GetByID(ctx, *state.OpenMembershipID)
	if err != nil {
		return nil, err
	}

	if m.CreditOwnerID != owner || m.ID != *state.OpenMembershipID {
		return nil, fmt.Errorf("%s: organizational membership disagrees with owner fence", op)
	}

	if requireActive && m.Status != model.ActiveBusinessPartnerMembershipStatus {
		return nil, purchasegate.ErrGuaranteeMembershipRestricted
	}

	partnerQ := c.guarantees.accounts.Tx(tx)
	var partner model.BusinessPartner
	switch {
	case lock:
		partner, err = partnerQ.LockBusinessPartner(ctx, m.BusinessPartnerID)

	case requireActive:
		partner, err = partnerQ.GetBusinessPartner(ctx, m.BusinessPartnerID)
	}

	if err != nil {
		return nil, err
	}

	if requireActive && partner.Status != model.ActiveBusinessPartnerStatus {
		return nil, purchasegate.ErrGuaranteeMembershipRestricted
	}

	return &m, nil
}
