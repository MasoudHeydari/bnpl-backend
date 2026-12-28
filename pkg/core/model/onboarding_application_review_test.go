package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOnboardingReviewTransitionsNeverAuthorizeFinancialActions(t *testing.T) {
	t.Parallel()
	require.True(t, OnboardingReviewStatus("").AllowsTransition(RetryableOnboardingReviewStatus, SystemDecisionActorType))
	require.False(t, OnboardingReviewStatus("").AllowsTransition(ApprovedRetryOnboardingReviewStatus, AdminDecisionActorType))
	require.False(t, RequiredOnboardingReviewStatus.AllowsTransition(ResolvedOnboardingReviewStatus, SystemDecisionActorType))
	require.True(t, RequiredOnboardingReviewStatus.AllowsTransition(ApprovedRetryOnboardingReviewStatus, AdminDecisionActorType))
	require.True(t, ApprovedRetryOnboardingReviewStatus.AllowsTransition(ResolvedOnboardingReviewStatus, SystemDecisionActorType))
	require.True(t, RequiredOnboardingReviewStatus.AllowsTransition(RejectedOnboardingReviewStatus, AdminDecisionActorType))
	require.False(t, RejectedOnboardingReviewStatus.AllowsTransition(ApprovedRetryOnboardingReviewStatus, AdminDecisionActorType))
	require.True(t, RejectedOnboardingReviewStatus.BlocksAdvance())
	require.True(t, RequiredOnboardingReviewStatus.BlocksAdvance())
	require.False(t, RetryableOnboardingReviewStatus.BlocksAdvance())
}
