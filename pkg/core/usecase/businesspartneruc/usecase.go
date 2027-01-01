package businesspartneruc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase creates and reads business partners.
type UseCase struct {
	pool      repo.Pool
	partners  repo.BusinessPartner
	identity  identityorg.OrganizationClient
	guarantee GuaranteeValidator
	clock     clock.Clock
}

// New constructs the business partner use case.
func New(
	pool repo.Pool,
	partners repo.BusinessPartner,
	identity identityorg.OrganizationClient,
	guarantee GuaranteeValidator,
	clk clock.Clock,
) (*UseCase, error) {
	const op = "businesspartneruc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if partners == nil {
		return nil, fmt.Errorf("%s: business partner repository is required", op)
	}

	if identity == nil {
		return nil, fmt.Errorf("%s: identity organization client is required", op)
	}

	if guarantee == nil {
		return nil, fmt.Errorf("%s: guarantee validator is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	return &UseCase{
		pool:      pool,
		partners:  partners,
		identity:  identity,
		guarantee: guarantee,
		clock:     clk,
	}, nil
}
