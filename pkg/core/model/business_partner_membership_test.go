package model_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestBusinessPartnerMembershipStatusCanTransitionTo(t *testing.T) {
	t.Parallel()

	const (
		pending            = model.PendingBusinessPartnerMembershipStatus
		active             = model.ActiveBusinessPartnerMembershipStatus
		suspended          = model.SuspendedBusinessPartnerMembershipStatus
		pendingTermination = model.PendingTerminationBusinessPartnerMembershipStatus
		terminated         = model.TerminatedBusinessPartnerMembershipStatus
	)

	allowed := map[model.BusinessPartnerMembershipStatus][]model.BusinessPartnerMembershipStatus{
		pending:            {active, terminated},
		active:             {suspended, pendingTermination, terminated},
		suspended:          {active, pendingTermination, terminated},
		pendingTermination: {active, suspended, terminated},
		terminated:         {},
	}

	all := []model.BusinessPartnerMembershipStatus{
		pending, active, suspended, pendingTermination, terminated,
	}

	for from, targets := range allowed {
		permitted := make(map[model.BusinessPartnerMembershipStatus]bool, len(targets))
		for _, target := range targets {
			permitted[target] = true
		}

		for _, to := range all {
			require.Equalf(
				t,
				permitted[to],
				from.CanTransitionTo(to),
				"%s -> %s",
				from,
				to,
			)
		}
	}
}

func TestCreditOwnerCreditStateValidate(t *testing.T) {
	t.Parallel()

	organizational := model.OrganizationalCreditScope

	err := model.CreditOwnerCreditState{ActiveScope: &organizational}.Validate()

	require.ErrorIs(t, err, model.ErrOrganizationalScopeWithoutMembership)
}
