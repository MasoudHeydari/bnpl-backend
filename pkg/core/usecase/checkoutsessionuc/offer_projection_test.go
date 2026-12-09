package checkoutsessionuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	checkoutv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v3"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
)

func TestCheckoutOffer_FrozenMonthlyFeeProjectionMatchesPersistedTerms(t *testing.T) {
	t.Parallel()

	due := time.Date(2027, time.January, 10, 12, 0, 0, 0, time.UTC)
	expires := due.Add(-time.Hour)
	installmentID := model.InstallmentID(uuid.New())
	installments := []model.Installment{{
		ID:                   installmentID,
		InstallmentOrder:     1,
		PrincipalAmountMinor: 10000,
		BaseFeeAmountMinor:   23,
		TotalAmountMinor:     10023,
		DueAt:                due,
		Currency:             model.IRRCurrency,
		Status:               model.OfferedInstallmentStatus,
	}}
	charges := []model.InstallmentCharge{{
		ID:            model.InstallmentChargeID(uuid.New()),
		InstallmentID: installmentID,
		AmountMinor:   23,
		Currency:      model.IRRCurrency,
		ChargeType:    model.BNPLFeeInstallmentChargeType,
		ChargeStatus:  model.OfferedInstallmentChargeStatus,
		PayerType:     model.CustomerInstallmentChargePayerType,
		RecipientType: model.PlatformInstallmentChargeRecipientType,
	}}
	policy := checkoutv3.New()
	terms := policy.Terms()
	frozen := model.FinancingPlanPresentation{Code: "pay_next_month", Version: 2, InstallmentCount: 1}
	terms.FinancingPlan = frozen
	selected := checkoutv3.NewConfigured(policy.Ref(), terms)
	allocation := model.CheckoutDecisionAllocation{
		RequestedAmountMinor:        10000,
		ApprovedFinancedAmountMinor: 10000,
		Currency:                    model.IRRCurrency,
		CreditKind:                  model.PayNextMonthCreditKind,
		InstallmentCount:            1,
		ExpiresAt:                   expires,
	}
	decision := model.Decision{Outcome: model.ApprovedDecisionOutcome, ExpiresAt: &expires}

	schedule, action, err := decisionuc.ProjectCheckoutPresentation(selected, allocation, installments, charges)
	require.NoError(t, err)

	offered, err := offerFromDecision(decisionuc.CreateOutput{
		Decision:                    decision,
		RequestedAmountMinor:        10000,
		ApprovedFinancedAmountMinor: 10000,
		Currency:                    model.IRRCurrency,
		InstallmentOffer:            &schedule,
		CheckoutAction:              &action,
		ExpiresAt:                   &expires,
	}, terms)
	require.NoError(t, err)

	persisted, err := offerFromPersistedDecision(
		decision,
		model.CheckoutSession{RequestedAmountMinor: 10000, Currency: model.IRRCurrency},
		allocation,
		installments,
		charges,
		selected,
	)
	require.NoError(t, err)
	require.Equal(t, offered, persisted)
	require.Equal(t, frozen, persisted.FinancingPlan)
	require.Zero(t, persisted.PayableNowAmountMinor)
	require.Equal(t, uint64(23), persisted.CustomerFinancingFeeAmountMinor)
	require.Equal(t, uint64(10023), persisted.TotalPayableAmountMinor)
	require.Equal(t, []OfferInstallment{{
		InstallmentOrder: 1, DueAt: due, PrincipalAmountMinor: 10000, BaseFeeAmountMinor: 23, TotalAmountMinor: 10023,
	}}, persisted.Installments)
}

func TestCheckoutOffer_PublicReasonUsesOnlySafeBusinessVocabulary(t *testing.T) {
	t.Parallel()

	reasons := []struct{ raw, public string }{
		{model.CreditLimitMissingDecisionReason, "CREDIT_NOT_ASSIGNED"},
		{model.MerchantCreditKindNotEnabledDecisionReason, "CREDIT_KIND_DISABLED"},
		{model.MonthlyPreviousCycleUnpaidDecisionReason, model.MonthlyPreviousCycleUnpaidDecisionReason},
		{model.NoAvailableCreditDecisionReason, "INSUFFICIENT_AVAILABLE_CREDIT"},
		{model.CollectionsDefaultBlocksNewCreditDecisionReason, "CREDIT_PURCHASE_NOT_ALLOWED"},
		{"INTERNAL_UNKNOWN", "CREDIT_PURCHASE_NOT_ALLOWED"},
	}
	for _, tt := range reasons {
		t.Run(tt.raw, func(t *testing.T) {
			t.Parallel()

			got := deniedOffer([]string{tt.raw})
			require.Equal(t, DeniedOfferOutcome, got.Outcome)
			require.Equal(t, tt.public, got.Reason.Code)
			require.Nil(t, got.OfferExpiresAt)
		})
	}

	mixed := deniedOffer([]string{model.CreditLimitMissingDecisionReason, model.CollectionsDefaultBlocksNewCreditDecisionReason})
	require.Equal(t, "CREDIT_PURCHASE_NOT_ALLOWED", mixed.Reason.Code)
}
