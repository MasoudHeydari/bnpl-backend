package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCanonicalPointActivationPlansRejectsDuplicateVersionsAndSorts(t *testing.T) {
	a := PointActivationPlanSelection{PlanID: FinancingPlanID{1}, PlanVersionID: FinancingPlanVersionID{1}}
	b := PointActivationPlanSelection{PlanID: FinancingPlanID{2}, PlanVersionID: FinancingPlanVersionID{2}}
	in := []PointActivationPlanSelection{b, a}
	ordered, err := CanonicalPointActivationPlans(in)
	require.NoError(t, err)
	require.Equal(t, []PointActivationPlanSelection{a, b}, ordered)
	require.Equal(t, []PointActivationPlanSelection{b, a}, in)

	_, err = CanonicalPointActivationPlans([]PointActivationPlanSelection{a, {PlanID: a.PlanID, PlanVersionID: b.PlanVersionID}})
	require.ErrorIs(t, err, ErrInvalidAcceptancePointTransition)
	_, err = CanonicalPointActivationPlans(nil)
	require.ErrorIs(t, err, ErrInvalidAcceptancePointTransition)
}
