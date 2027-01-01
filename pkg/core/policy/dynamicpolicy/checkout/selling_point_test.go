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
				MerchantProfile: merchant, AcceptancePoint: &point, AcceptedPointCurrency: "IRR", PointMaxPurchaseAmountMinor: 5000, PointMaxRepaymentTenureMonths: 12,
				HasCreditAccount: true,
				CreditAccount:    model.CreditAccount{Status: model.ActiveCreditAccountStatus, Currency: "IRR", LimitAmountMinor: 5000},
			}
			eligibility, financing := checkout.EvaluateTerms(policy, input)
			require.Equal(t, model.ApprovedDecisionOutcome, eligibility.Outcome)
			require.EqualValues(t, 1000, financing.FinancedAmountMinor)

			// Publication authorizes only this active Point, not the whole
			// pending-review merchant nor another Point or outlet.
			published := point
			published.Status = model.ActiveAcceptancePointStatus
			published.LifecycleRevision = 2
			live := input
			live.MerchantProfile.Status = model.PendingReviewMerchantStatus
			live.AcceptancePoint = &published
			live.PublishedPointActivationRevision = 2
			live.MerchantProfile.Currencies = nil
			live.MerchantProfile.Currency = ""
			live.MerchantProfile.MaxAmountMinor = 0
			require.Equal(t, model.ApprovedDecisionOutcome, policy.EvaluateEligibility(live).Outcome)
			missingCurrency := live
			missingCurrency.AcceptedPointCurrency = ""
			missingCurrency.MerchantProfile.Currencies = []model.Currency{"IRR"}
			require.Equal(t, []string{model.CurrencyNotSupportedDecisionReason}, policy.EvaluateEligibility(missingCurrency).ReasonCodes)
			wrongCurrency := missingCurrency
			wrongCurrency.AcceptedPointCurrency = "USD"
			require.Equal(t, []string{model.CurrencyNotSupportedDecisionReason}, policy.EvaluateEligibility(wrongCurrency).ReasonCodes)
			outletCurrency := input
			outletCurrency.AcceptancePoint = nil
			outletCurrency.MerchantOutlet = &model.MerchantOutlet{ExternalMerchantID: merchant.ExternalMerchantID, Status: model.ActiveOutletStatus}
			require.Equal(t, model.ApprovedDecisionOutcome, policy.EvaluateEligibility(outletCurrency).Outcome)
			outletCurrency.MerchantProfile.Currencies = nil
			require.Equal(t, []string{model.CurrencyNotSupportedDecisionReason}, policy.EvaluateEligibility(outletCurrency).ReasonCodes)
			pointLimit := live
			pointLimit.MerchantProfile.MaxAmountMinor = 1
			pointLimit.MerchantProfile.MaxTenureMonths = 1
			require.Equal(t, model.ApprovedDecisionOutcome, policy.EvaluateEligibility(pointLimit).Outcome)
			pointLimit.PointMaxPurchaseAmountMinor = 999
			require.Equal(t, []string{model.RequestedAmountExceedsMerchantLimitDecisionReason}, policy.EvaluateEligibility(pointLimit).ReasonCodes)
			pointLimit.PointMaxPurchaseAmountMinor = 5000
			pointLimit.PointMaxRepaymentTenureMonths = 0
			require.Equal(t, []string{model.InstallmentCountNotSupportedDecisionReason}, policy.EvaluateEligibility(pointLimit).ReasonCodes)
			stale := live
			stale.PublishedPointActivationRevision = 1
			require.Equal(t, model.DeniedDecisionOutcome, policy.EvaluateEligibility(stale).Outcome)
			shadow := live
			shadow.PublishedPointActivationRevision = 0
			require.Equal(t, model.DeniedDecisionOutcome, policy.EvaluateEligibility(shadow).Outcome)
			inactive := live
			inactive.MerchantProfile.Status = model.SuspendedMerchantStatus
			require.Equal(t, model.DeniedDecisionOutcome, policy.EvaluateEligibility(inactive).Outcome)
			outletOnly := live
			outletOnly.AcceptancePoint = nil
			outletOnly.PublishedPointActivationRevision = 0
			outletOnly.MerchantOutlet = &model.MerchantOutlet{ExternalMerchantID: merchant.ExternalMerchantID, Status: model.ActiveOutletStatus}
			require.Equal(t, model.DeniedDecisionOutcome, policy.EvaluateEligibility(outletOnly).Outcome)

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
