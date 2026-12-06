package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ purchasegate.OrganizationalGuarantee = (*OwnerCapacityChecker)(nil)

// OwnerCapacityChecker asserts guarantee capacity for credit owners that
// currently draw organizational credit. Non-organizational owners are skipped.
//
// It implements purchasegate.OrganizationalGuarantee. Capacity reads run on
// their own connections outside the caller's transaction (same TOCTOU posture
// as EnsureActiveGuarantee); callers that raise limits should still hold the
// credit-owner lock around the subsequent write.
type OwnerCapacityChecker struct {
	pool         repo.Pool
	owners       repo.CreditOwner
	memberships  repo.BusinessPartnerMembership
	guarantees   *GuaranteeValidator
}

// NewOwnerCapacityChecker constructs an owner-scoped guarantee capacity checker.
func NewOwnerCapacityChecker(
	pool repo.Pool,
	owners repo.CreditOwner,
	memberships repo.BusinessPartnerMembership,
	guarantees *GuaranteeValidator,
) (*OwnerCapacityChecker, error) {
	const op = "agreementuc.NewOwnerCapacityChecker"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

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
		pool:        pool,
		owners:      owners,
		memberships: memberships,
		guarantees:  guarantees,
	}, nil
}

// AssertForOwner requires spare guarantee capacity when the owner is
// organizational. Personal-scope owners always succeed.
func (c *OwnerCapacityChecker) AssertForOwner(
	ctx context.Context,
	creditOwnerID model.CreditOwnerID,
	additionalMinor uint64,
) error {
	const op = "agreementuc.OwnerCapacityChecker.AssertForOwner"

	if creditOwnerID.IsZero() {
		return fmt.Errorf("%s: credit owner id is required", op)
	}

	var (
		state   model.CreditOwnerCreditState
		partner model.BusinessPartnerID
	)

	err := c.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		ownerQ := c.owners.Conn(conn)

		loaded, err := ownerQ.GetCreditState(ctx, creditOwnerID)
		if err != nil {
			return fmt.Errorf("%s: load credit owner state: %w", op, err)
		}

		state = loaded
		if !state.IsOrganizational() {
			return nil
		}

		if !state.HasOpenMembership() {
			return fmt.Errorf("%s: organizational scope without open membership", op)
		}

		membershipQ := c.memberships.Conn(conn)
		membership, err := membershipQ.GetByID(ctx, *state.OpenMembershipID)
		if err != nil {
			return fmt.Errorf("%s: load open membership: %w", op, err)
		}

		partner = membership.BusinessPartnerID

		return nil
	})
	if err != nil {
		return err
	}

	if !state.IsOrganizational() {
		return nil
	}

	_, err = c.guarantees.AssertCapacity(ctx, partner, additionalMinor)
	if err != nil {
		return fmt.Errorf("%s: assert capacity: %w", op, err)
	}

	return nil
}
