package v1_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	v1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
)

var fixtureNow = time.Date(
	2026,
	7,
	21,
	12,
	0,
	0,
	0,
	time.UTC,
)

func eligibleEligibilityInput() checkout.EligibilityInput {
	expiresAt := time.Date(
		2027,
		1,
		1,
		0,
		0,
		0,
		0,
		time.UTC,
	)

	merchantID := model.ExternalMerchantID(uuid.New())
	outlet := model.MerchantOutlet{
		ID:                 model.MerchantOutletID(uuid.New()),
		ExternalMerchantID: merchantID,
		Status:             model.ActiveOutletStatus,
		Presences:          []model.OutletPresence{model.OutletPresenceVirtual},
		Jurisdiction:       model.IRJurisdiction,
	}

	return checkout.EligibilityInput{
		Now:                  fixtureNow,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
		CustomerProfile: model.CustomerProfile{
			ID:                 model.CustomerID(uuid.New()),
			ExternalCustomerID: model.ExternalCustomerID(uuid.New()),
			Jurisdiction:       model.IRJurisdiction,
			Status:             model.ActiveCustomerStatus,
		},
		MerchantProfile: model.MerchantProfile{
			ID:                 model.MerchantProfileID(uuid.New()),
			ExternalMerchantID: merchantID,
			Status:             model.ActiveMerchantStatus,
			Currencies:         []model.Currency{model.IRRCurrency},
			MaxAmountMinor:     1_000_000,
			Currency:           model.IRRCurrency,
			MaxTenureMonths:    12,
			Jurisdiction:       model.IRJurisdiction,
		},
		MerchantOutlet: &outlet,
		CreditAccount: model.CreditAccount{
			LimitAmountMinor: 500_000,
			Currency:         model.IRRCurrency,
			Status:           model.ActiveCreditAccountStatus,
			ExpiresAt:        &expiresAt,
		},
		HasCreditAccount: true,
	}
}

func TestEvaluateEligibility_Approved(t *testing.T) {
	t.Parallel()

	policy := v1.New()
	result := policy.EvaluateEligibility(eligibleEligibilityInput())

	require.Equal(t, model.ApprovedDecisionOutcome, result.Outcome)
	require.Empty(t, result.ReasonCodes)
	require.Equal(t, model.IRJurisdiction, result.Jurisdiction)
}

func TestEvaluateEligibility_DenialBranches(t *testing.T) {
	t.Parallel()

	otherMerchant := model.ExternalMerchantID(uuid.New())
	requestedOutletID := model.MerchantOutletID(uuid.New())

	tests := []struct {
		name       string
		mutate     func(*checkout.EligibilityInput)
		wantReason string
	}{
		{
			name: "inactive customer profile",
			mutate: func(in *checkout.EligibilityInput) {
				in.CustomerProfile.Status = model.DeactivatedCustomerStatus
			},
			wantReason: model.CustomerProfileNotActiveDecisionReason,
		},
		{
			name: "inactive merchant profile",
			mutate: func(in *checkout.EligibilityInput) {
				in.MerchantProfile.Status = model.SuspendedMerchantStatus
			},
			wantReason: model.MerchantProfileNotActiveDecisionReason,
		},
		{
			name: "outlet required but missing",
			mutate: func(in *checkout.EligibilityInput) {
				in.MerchantOutlet = nil
			},
			wantReason: model.MerchantOutletRequiredDecisionReason,
		},
		{
			name: "outlet belongs to another merchant",
			mutate: func(in *checkout.EligibilityInput) {
				in.MerchantOutlet = &model.MerchantOutlet{
					ID:                 requestedOutletID,
					ExternalMerchantID: otherMerchant,
					Status:             model.ActiveOutletStatus,
				}
			},
			wantReason: model.MerchantOutletDoesNotBelongToMerchantDecisionReason,
		},
		{
			name: "outlet inactive",
			mutate: func(in *checkout.EligibilityInput) {
				in.MerchantOutlet = &model.MerchantOutlet{
					ID:                 requestedOutletID,
					ExternalMerchantID: in.MerchantProfile.ExternalMerchantID,
					Status:             model.DeactivatedOutletStatus,
				}
			},
			wantReason: model.MerchantOutletNotActiveDecisionReason,
		},
		{
			name: "outlet jurisdiction mismatch",
			mutate: func(in *checkout.EligibilityInput) {
				in.MerchantOutlet = &model.MerchantOutlet{
					ID:                 requestedOutletID,
					ExternalMerchantID: in.MerchantProfile.ExternalMerchantID,
					Status:             model.ActiveOutletStatus,
					Jurisdiction:       model.Jurisdiction("US"),
				}
			},
			wantReason: model.JurisdictionMismatchDecisionReason,
		},
		{
			name: "merchant jurisdiction mismatch",
			mutate: func(in *checkout.EligibilityInput) {
				in.MerchantProfile.Jurisdiction = model.Jurisdiction("US")
			},
			wantReason: model.JurisdictionMismatchDecisionReason,
		},
		{
			name: "currency not supported",
			mutate: func(in *checkout.EligibilityInput) {
				in.MerchantProfile.Currencies = []model.Currency{model.USDCurrency}
			},
			wantReason: model.CurrencyNotSupportedDecisionReason,
		},
		{
			name: "installment count exceeds tenure",
			mutate: func(in *checkout.EligibilityInput) {
				in.MerchantProfile.MaxTenureMonths = 1
			},
			wantReason: model.InstallmentCountNotSupportedDecisionReason,
		},
		{
			name: "merchant amount currency mismatch",
			mutate: func(in *checkout.EligibilityInput) {
				in.MerchantProfile.Currency = model.USDCurrency
			},
			wantReason: model.MerchantAmountCurrencyMismatchDecisionReason,
		},
		{
			name: "requested amount exceeds merchant limit",
			mutate: func(in *checkout.EligibilityInput) {
				in.MerchantProfile.MaxAmountMinor = 1
			},
			wantReason: model.RequestedAmountExceedsMerchantLimitDecisionReason,
		},
		{
			name: "credit limit missing",
			mutate: func(in *checkout.EligibilityInput) {
				in.HasCreditAccount = false
				in.CreditAccount = model.CreditAccount{}
			},
			wantReason: model.CreditLimitMissingDecisionReason,
		},
		{
			name: "credit limit not active",
			mutate: func(in *checkout.EligibilityInput) {
				in.CreditAccount.Status = model.RevokedCreditAccountStatus
			},
			wantReason: model.CreditLimitNotActiveDecisionReason,
		},
		{
			name: "credit limit currency mismatch",
			mutate: func(in *checkout.EligibilityInput) {
				in.CreditAccount.Currency = model.USDCurrency
			},
			wantReason: model.CurrencyNotSupportedDecisionReason,
		},
		{
			name: "credit limit expired at exact boundary",
			mutate: func(in *checkout.EligibilityInput) {
				expiredAt := fixtureNow
				in.CreditAccount.ExpiresAt = &expiredAt
			},
			wantReason: model.CreditLimitExpiredDecisionReason,
		},
	}

	policy := v1.New()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			input := eligibleEligibilityInput()
			tt.mutate(&input)

			result := policy.EvaluateEligibility(input)

			require.Equal(t, model.DeniedDecisionOutcome, result.Outcome)
			require.Equal(t, []string{tt.wantReason}, result.ReasonCodes)
		})
	}
}
