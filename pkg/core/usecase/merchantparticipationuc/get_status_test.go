package merchantparticipationuc_test

import (
	"testing"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

func statusRepoMocks(t *testing.T) merchantparticipationuc.StatusRepositories {
	t.Helper()

	return merchantparticipationuc.StatusRepositories{
		Outlets:   mock.NewMerchantOutlet(t),
		Financing: &statusOnlyFinancingRepo{},
		Channels:  &statusOnlyChannelRepo{},
		Plans:     &statusOnlyPlanRepo{},
	}
}

// These dependencies are deliberately unused by the submission and lifecycle tests.
type statusOnlyFinancingRepo struct {
	repo.MerchantFinancingEligibility
}
type statusOnlyChannelRepo struct {
	repo.MerchantPurchaseChannelEligibility
}
type statusOnlyPlanRepo struct{ repo.FinancingPlan }
