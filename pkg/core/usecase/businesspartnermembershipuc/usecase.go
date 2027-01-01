package businesspartnermembershipuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PartnerValidator proves a business partner may back organizational credit.
//
// Implementations may perform network I/O; the use case calls it outside any
// database transaction.
type PartnerValidator interface {
	// ValidatePartnerForCredit requires an active partner, an ACTIVE Identity
	// organization, and an active guarantee. Any other outcome is an error.
	ValidatePartnerForCredit(
		ctx context.Context,
		businessPartnerID model.BusinessPartnerID,
	) (model.BusinessPartner, error)

	// ValidatePartnerForCreditTx checks BNPL state and the guarantee under
	// the shared partner fence, using only the supplied transaction.
	ValidatePartnerForCreditTx(context.Context, repo.Tx, model.BusinessPartnerID) error
}

// UseCase manages the membership lifecycle and credit scope of credit owners.
type UseCase struct {
	pool             repo.Pool
	partners         repo.BusinessPartner
	memberships      repo.BusinessPartnerMembership
	creditOwners     repo.CreditOwner
	decisions        repo.Decision
	partnerValidator PartnerValidator
	receipts         repo.CommandReceipts
	clock            clock.Clock
}

// New constructs the membership lifecycle use case.
func New(
	pool repo.Pool,
	partners repo.BusinessPartner,
	memberships repo.BusinessPartnerMembership,
	creditOwners repo.CreditOwner,
	decisions repo.Decision,
	partnerValidator PartnerValidator,
	receipts repo.CommandReceipts,
	clk clock.Clock,
) (*UseCase, error) {
	const op = "businesspartnermembershipuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if partners == nil {
		return nil, fmt.Errorf("%s: business partner repository is required", op)
	}

	if memberships == nil {
		return nil, fmt.Errorf("%s: membership repository is required", op)
	}

	if creditOwners == nil {
		return nil, fmt.Errorf("%s: credit owner repository is required", op)
	}

	if decisions == nil {
		return nil, fmt.Errorf("%s: decision repository is required", op)
	}

	if partnerValidator == nil {
		return nil, fmt.Errorf("%s: partner validator is required", op)
	}

	if receipts == nil {
		return nil, fmt.Errorf("%s: command receipt repository is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	return &UseCase{
		pool:             pool,
		partners:         partners,
		memberships:      memberships,
		creditOwners:     creditOwners,
		decisions:        decisions,
		partnerValidator: partnerValidator,
		receipts:         receipts,
		clock:            clk,
	}, nil
}
