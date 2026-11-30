package merchantuc

import (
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
