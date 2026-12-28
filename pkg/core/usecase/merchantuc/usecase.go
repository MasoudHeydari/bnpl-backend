package merchantuc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase reads merchant profiles, outlets, and sales.
type UseCase struct {
	pool            repo.Pool
	merchantProfile repo.MerchantProfile
	outlet          repo.MerchantOutlet
	contract        repo.Contract
}

// New constructs a merchant query use case.
func New(
	pool repo.Pool,
	merchantProfile repo.MerchantProfile,
	outlet repo.MerchantOutlet,
	contract repo.Contract,
) *UseCase {
	return &UseCase{
		pool:            pool,
		merchantProfile: merchantProfile,
		outlet:          outlet,
		contract:        contract,
	}
}

// Validate checks required merchant read dependencies during application wiring.
func (uc *UseCase) Validate() error {
	const op = "merchantuc.UseCase.Validate"

	if uc == nil || uc.pool == nil {
		return fmt.Errorf("%s: pool is required", op)
	}

	if uc.merchantProfile == nil {
		return fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if uc.outlet == nil {
		return fmt.Errorf("%s: merchant outlet repository is required", op)
	}

	if uc.contract == nil {
		return fmt.Errorf("%s: contract repository is required", op)
	}

	return nil
}
