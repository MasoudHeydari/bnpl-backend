package checkout_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v2"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v3"
)

func TestCheckoutPoliciesEvaluateExactAcceptancePoint(t *testing.T) {
	now := time.Now().UTC()
	merchant := model.MerchantProfile{
		ID: model.MerchantProfileID(uuid.New()), ExternalMerchantID: model.ExternalMerchantID(uuid.New()),
		Status: model.ActiveMerchantStatus, Jurisdiction: model.IRJurisdiction,
		Currencies: []model.Currency{"IRR"}, Currency: "IRR", MaxAmountMinor: 5000,
	}
	point, err := model.NewMerchantAcceptancePoint(
		model.MerchantAcceptancePointID(uuid.New()),
		merchant,
		"social",
		model.SalesChannelSnapshot{
			ID: "social", ExternalMerchantID: merchant.ExternalMerchantID, Status: model.ActiveSalesChannel,
			Kind: model.SocialMediaSalesChannel, ReferenceVersion: "1", DestinationRevision: "1", ObservedAt: now,
		},
	)
	require.NoError(t, err)

	for _, policy := range []checkout.Policy{v1.New(), v2.New(), v3.New()} {
		t.Run(policy.Ref().Version, func(t *testing.T) {
			input := checkout.EligibilityInput{
				Now: now, RequestedAmountMinor: 1000, Currency: "IRR",
				CustomerProfile: model.CustomerProfile{Status: model.ActiveCustomerStatus, Jurisdiction: model.IRJurisdiction},
				MerchantProfile: merchant, AcceptancePoint: &point,
				HasCreditAccount: true,
				CreditAccount:    model.CreditAccount{Status: model.ActiveCreditAccountStatus, Currency: "IRR", LimitAmountMinor: 5000},
			}
			eligibility, financing := checkout.EvaluateTerms(policy, input)
			require.Equal(t, model.ApprovedDecisionOutcome, eligibility.Outcome)
			require.EqualValues(t, 1000, financing.FinancedAmountMinor)

			missing := input
			missing.AcceptancePoint = nil
			require.Equal(t, []string{model.MerchantOutletRequiredDecisionReason}, policy.EvaluateEligibility(missing).ReasonCodes)

			mixed := input
			mixed.MerchantOutlet = &model.MerchantOutlet{ExternalMerchantID: merchant.ExternalMerchantID, Status: model.ActiveOutletStatus}
			require.Equal(t, []string{model.MerchantSellingPointAmbiguousDecisionReason}, policy.EvaluateEligibility(mixed).ReasonCodes)

			suspended := point
			suspended.Status = model.SuspendedAcceptancePointStatus
			input.AcceptancePoint = &suspended
			require.Equal(t, []string{model.MerchantAcceptancePointNotReadyDecisionReason}, policy.EvaluateEligibility(input).ReasonCodes)

			foreign := point
			foreign.MerchantProfileID = model.MerchantProfileID(uuid.New())
			input.AcceptancePoint = &foreign
			require.Equal(t, []string{model.MerchantAcceptancePointInvalidDecisionReason}, policy.EvaluateEligibility(input).ReasonCodes)

			input.AcceptancePoint = &point
			input.RequestedAmountMinor = 6000
			require.Equal(t, []string{model.RequestedAmountExceedsMerchantLimitDecisionReason}, policy.EvaluateEligibility(input).ReasonCodes)
		})
	}
}
