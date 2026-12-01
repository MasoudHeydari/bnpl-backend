package merchantreferenceuc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase refreshes local Merchant/Outlet projections from Reference.
type UseCase struct {
	pool          repo.Pool
	inbox         repo.Inbox
	profiles      repo.MerchantProfile
	outlets       repo.MerchantOutlet
	reference     merchant.ReferenceClient
	participation merchant.Client
	versions      repo.MerchantReferenceVersions
	clock         clock.Clock
}

// New constructs the reference projection use case.
func New(
	pool repo.Pool,
	inbox repo.Inbox,
	profiles repo.MerchantProfile,
	outlets repo.MerchantOutlet,
	reference merchant.ReferenceClient,
	participation merchant.Client,
	versions repo.MerchantReferenceVersions,
	clk clock.Clock,
) (*UseCase, error) {
	const op = "merchantreferenceuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if inbox == nil {
		return nil, fmt.Errorf("%s: inbox is required", op)
	}

	if profiles == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if outlets == nil {
		return nil, fmt.Errorf("%s: merchant outlet repository is required", op)
	}

	if versions == nil {
		return nil, fmt.Errorf("%s: merchant reference versions repository is required", op)
	}

	if participation == nil {
		return nil, fmt.Errorf("%s: participation client is required", op)
	}

	if reference == nil {
		return nil, fmt.Errorf("%s: reference client is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	return &UseCase{
		pool:          pool,
		inbox:         inbox,
		profiles:      profiles,
		outlets:       outlets,
		reference:     reference,
		participation: participation,
		versions:      versions,
		clock:         clk,
	}, nil
}
