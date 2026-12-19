package merchanteligibilityuc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase manages merchant financing and channel eligibility.
type UseCase struct {
	pool              repo.Pool
	merchantProfile   repo.MerchantProfile
	financingPlan     repo.FinancingPlan
	financingEligible repo.MerchantFinancingEligibility
	channelEligible   repo.MerchantPurchaseChannelEligibility
	decisions         repo.Decision
	fingerprintHasher fingerprint.Hasher
	clock             clock.Clock
	agreements        repo.Agreement
	versions          repo.MerchantReferenceVersions
	commandReceipts   repo.CommandReceipts
	evidence          repo.ManagedPolicy
}

// New constructs the eligibility use case.
func New(
	pool repo.Pool,
	merchantProfile repo.MerchantProfile,
	financingPlan repo.FinancingPlan,
	financingEligibility repo.MerchantFinancingEligibility,
	channelEligibility repo.MerchantPurchaseChannelEligibility,
	decisions repo.Decision,
	fingerprintHasher fingerprint.Hasher,
	clk clock.Clock,
	agreements repo.Agreement,
	commandReceipts repo.CommandReceipts,
	managed repo.ManagedPolicy,
	versions repo.MerchantReferenceVersions,
) (*UseCase, error) {
	const op = "merchanteligibilityuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if merchantProfile == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if financingPlan == nil {
		return nil, fmt.Errorf("%s: financing plan repository is required", op)
	}

	if financingEligibility == nil {
		return nil, fmt.Errorf("%s: financing eligibility repository is required", op)
	}

	if channelEligibility == nil {
		return nil, fmt.Errorf("%s: channel eligibility repository is required", op)
	}

	if decisions == nil {
		return nil, fmt.Errorf("%s: decision repository is required", op)
	}

	if fingerprintHasher == nil {
		return nil, fmt.Errorf("%s: fingerprint hasher is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if agreements == nil {
		return nil, fmt.Errorf("%s: agreement repository is required", op)
	}

	if commandReceipts == nil {
		return nil, fmt.Errorf("%s: command receipts repository is required", op)
	}

	if managed == nil {
		return nil, fmt.Errorf("%s: managed policy repository is required", op)
	}

	if versions == nil {
		return nil, fmt.Errorf("%s: merchant reference versions repository is required", op)
	}

	return &UseCase{
		versions:          versions,
		agreements:        agreements,
		evidence:          managed,
		commandReceipts:   commandReceipts,
		pool:              pool,
		merchantProfile:   merchantProfile,
		financingPlan:     financingPlan,
		financingEligible: financingEligibility,
		channelEligible:   channelEligibility,
		decisions:         decisions,
		fingerprintHasher: fingerprintHasher,
		clock:             clk,
	}, nil
}
