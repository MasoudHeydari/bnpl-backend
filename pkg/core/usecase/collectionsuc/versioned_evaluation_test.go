package collectionsuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
)

type scriptedPortfolioPolicy struct {
	collections.Policy
	assess func([]collections.ObligationFact) collections.Evaluation
}

func (p scriptedPortfolioPolicy) Evaluate(facts []collections.ObligationFact, _ time.Time, _ bool) collections.Evaluation {
	return p.assess(facts)
}

func TestEvaluateHistoricalObligationGroupsAndPinnedOpeningRecoveryGate(t *testing.T) {
	t.Parallel()
	a := model.InstallmentID(uuid.MustParse("00000000-0000-0000-0000-000000000001"))
	b := model.InstallmentID(uuid.MustParse("00000000-0000-0000-0000-000000000002"))
	now := time.Date(
		2026,
		12,
		8,
		0,
		0,
		0,
		0,
		time.UTC,
	)
	base := collectionsv3.New(time.UTC)

	var openingCalls int
	opening := scriptedPortfolioPolicy{base, func(f []collections.ObligationFact) collections.Evaluation {
		openingCalls++
		require.Len(t, f, 2, "pinned opening evaluator applies to all obligations")
		return collections.Evaluation{IsRecovered: false}
	}}
	first := scriptedPortfolioPolicy{base, func(f []collections.ObligationFact) collections.Evaluation {
		require.Len(t, f, 1)
		require.Equal(t, a, f[0].InstallmentID)
		return collections.Evaluation{IsRecovered: true, BlocksNewCredit: true, IsDefaultEligible: true, TriggerInstallmentIDs: []model.InstallmentID{a}}
	}}
	second := scriptedPortfolioPolicy{base, func(f []collections.ObligationFact) collections.Evaluation {
		require.Len(t, f, 1)
		require.Equal(t, b, f[0].InstallmentID)
		return collections.Evaluation{IsRecovered: true, IsDefaultEligible: true, TriggerInstallmentIDs: []model.InstallmentID{b}}
	}}

	out := evaluateVersionedGroups([]obligationGroup{
		{evaluator: second, facts: []collections.ObligationFact{{InstallmentID: b}}},
		{evaluator: first, facts: []collections.ObligationFact{{InstallmentID: a}}},
	}, now, true, opening)
	require.Equal(t, 1, openingCalls)
	require.False(t, out.IsRecovered)
	require.True(t, out.BlocksNewCredit)
	require.True(t, out.IsDefaultEligible)
	require.Equal(t, []model.InstallmentID{a, b}, out.TriggerInstallmentIDs)
}
