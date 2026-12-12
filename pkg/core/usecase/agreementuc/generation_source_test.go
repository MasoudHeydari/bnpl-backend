package agreementuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestNewAuthoritativeGenerationSourceValidatesDependencies(t *testing.T) {
	h := newHarness(t)

	type dependencies struct {
		pool     repo.Pool
		profiles repo.MerchantProfile
		partners repo.BusinessPartner
		plans    repo.FinancingPlan
		merchant merchant.ReferenceClient
		identity identityorg.OrganizationClient
		policies AgreementPolicies
		clock    clock.Clock
	}
	valid := dependencies{
		pool:     fakePool{},
		profiles: h.uc.merchantProfiles,
		partners: mock.NewBusinessPartner(t),
		plans:    unusedGenerationPlans{},
		merchant: mock.NewMerchantReferenceClient(t),
		identity: unusedGenerationIdentity{},
		policies: unusedGenerationPolicies{},
		clock:    h.uc.clock,
	}
	construct := func(deps dependencies) (*AuthoritativeGenerationSource, error) {
		return NewAuthoritativeGenerationSource(
			deps.pool,
			deps.profiles,
			deps.partners,
			deps.plans,
			deps.merchant,
			deps.identity,
			deps.policies,
			model.AgreementPartyFacts{},
			deps.clock,
		)
	}
	source, err := construct(valid)
	require.NoError(t, err)
	require.NotNil(t, source)

	for _, tc := range []struct {
		want   string
		remove func(*dependencies)
	}{
		{want: "pool is required", remove: func(d *dependencies) { d.pool = nil }},
		{want: "merchant profile repository is required", remove: func(d *dependencies) { d.profiles = nil }},
		{want: "business partner repository is required", remove: func(d *dependencies) { d.partners = nil }},
		{want: "financing plan repository is required", remove: func(d *dependencies) { d.plans = nil }},
		{want: "merchant reference client is required", remove: func(d *dependencies) { d.merchant = nil }},
		{want: "organization reference client is required", remove: func(d *dependencies) { d.identity = nil }},
		{want: "managed agreement policies is required", remove: func(d *dependencies) { d.policies = nil }},
		{want: "clock is required", remove: func(d *dependencies) { d.clock = nil }},
	} {
		t.Run(tc.want, func(t *testing.T) {
			deps := valid
			tc.remove(&deps)
			source, err := construct(deps)
			require.ErrorContains(t, err, tc.want)
			require.Nil(t, source)
		})
	}
}

// The constructor does not query its collaborators. These stand-ins expose
// only their required interface and fail if an operation is called.
type unusedGenerationPlans struct{ repo.FinancingPlan }
type unusedGenerationIdentity struct{ identityorg.OrganizationClient }
type unusedGenerationPolicies struct{ AgreementPolicies }
