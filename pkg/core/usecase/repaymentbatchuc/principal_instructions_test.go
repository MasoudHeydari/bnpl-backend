package repaymentbatchuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func recognizedPrincipalObligation() Obligation {
	contractID := model.ContractID(uuid.New())
	customer := model.CustomerID(uuid.New())
	merchant := model.MerchantProfileID(uuid.New())
	account := model.CreditAccountID(uuid.New())
	entitlement := model.ExternalMerchantEntitlementID(uuid.New())
	recognizedAt := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	return Obligation{
		Installment: model.Installment{
			ID: model.InstallmentID(uuid.New()), ContractID: &contractID, CustomerID: customer,
			MerchantProfileID: merchant, Currency: model.IRRCurrency, Status: model.DueInstallmentStatus,
			PrincipalAmountMinor: 1000, TotalAmountMinor: 1000,
		},
		Contract: model.Contract{
			ID: contractID, CustomerID: customer, MerchantProfileID: merchant, CreditAccountID: account,
			Currency: model.IRRCurrency, Status: model.ActiveContractStatus,
			ActivatedAt: &recognizedAt, FinancialMerchantEntitlementID: &entitlement,
		},
		CreditAccount: model.CreditAccount{ID: account, CustomerID: customer, Currency: model.IRRCurrency, CreditKind: model.PayInInstallmentsCreditKind},
		Merchant:      model.MerchantProfile{ID: merchant, ExternalMerchantID: model.ExternalMerchantID(uuid.New())},
		PayableMinor:  1000,
	}
}

func TestPrincipalFinancialInstructionsResolverRecognizedCollection(t *testing.T) {
	t.Parallel()

	r := NewPrincipalFinancialInstructionsResolver()
	o := recognizedPrincipalObligation()
	result, err := r.Resolve(t.Context(), []Obligation{o})
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.Empty(t, result[0].FundingShares)
	require.Len(t, result[0].Components, 1)
	component := result[0].Components[0]
	entitlement := o.Contract.FinancialMerchantEntitlementID.String()
	require.Equal(t, collectionpayment.PrincipalComponent, component.Kind)
	require.Equal(t, entitlement, component.FinancialClaimID)
	require.Equal(t, o.Installment.PrincipalAmountMinor, component.NetMinor)
	require.Equal(t, component.NetMinor, component.GrossMinor)
	require.Equal(t, *o.Contract.ActivatedAt, component.Assessment.AssessedAt)
	require.Equal(t, o.Installment.ID.String(), component.Assessment.SourceID)
	require.Len(t, component.Allocations, 1)
	allocation := component.Allocations[0]
	require.Equal(t, collectionpayment.ReceivableRecoveryPurpose, allocation.Purpose)
	require.Equal(t, "platform", allocation.BeneficiaryType)
	require.Empty(t, allocation.BeneficiaryID)
	require.Nil(t, allocation.FundingShareID)
	require.Equal(t, entitlement, allocation.RecognitionReference)
	require.Equal(t, entitlement, allocation.EntitlementReference)
	require.Equal(t, "bnpl.principal.receivable_recovery", allocation.RuleReference)
	require.Equal(t, "1", allocation.RuleVersion)
	require.Equal(t, component.NetMinor, allocation.AmountMinor)
}

func TestPrincipalFinancialInstructionsResolverRefusesUnsupportedEconomics(t *testing.T) {
	t.Parallel()

	r := NewPrincipalFinancialInstructionsResolver()
	for name, mutate := range map[string]func(*Obligation){
		"unrecognized":           func(o *Obligation) { o.Contract.FinancialMerchantEntitlementID = nil },
		"no activation evidence": func(o *Obligation) { o.Contract.ActivatedAt = nil },
		"canceled contract":      func(o *Obligation) { o.Contract.Status = model.CanceledContractStatus },
		"wrong merchant":         func(o *Obligation) { o.Merchant.ID = model.MerchantProfileID(uuid.New()) },
		"charge included": func(o *Obligation) {
			o.Charges = []model.InstallmentCharge{{PayerType: model.CustomerInstallmentChargePayerType, ChargeStatus: model.AppliedInstallmentChargeStatus, AmountMinor: 10}}
			o.PayableMinor += 10
		},
		"unsupported partial payment": func(o *Obligation) { o.Installment.PaidAmountMinor = 10 },
		"upfront":                     func(o *Obligation) { o.Installment.UpfrontAmountMinor = 10 },
		"wrong amount":                func(o *Obligation) { o.PayableMinor-- },
		"wrong currency":              func(o *Obligation) { o.Installment.Currency = model.USDCurrency },
	} {
		t.Run(name, func(t *testing.T) {
			o := recognizedPrincipalObligation()
			mutate(&o)
			result, err := r.Resolve(t.Context(), []Obligation{o})
			require.Error(t, err)
			require.Empty(t, result)
		})
	}
}

// Released collections may be recomposed with a new operation ID, never new
// economic component/allocation identities for an unchanged obligation.
func TestPrincipalFinancialInstructionsResolverStableEconomicIdentity(t *testing.T) {
	t.Parallel()

	first := recognizedPrincipalObligation()
	second := recognizedPrincipalObligation()
	a, err := NewPrincipalFinancialInstructionsResolver().Resolve(t.Context(), []Obligation{first})
	require.NoError(t, err)

	b, err := NewPrincipalFinancialInstructionsResolver().Resolve(t.Context(), []Obligation{second, first})
	require.NoError(t, err)

	require.Equal(t, a[0], b[1])
	require.NotEqual(t, a[0].Components[0].ID, b[0].Components[0].ID)
	require.NotEqual(t, a[0].Components[0].Allocations[0].ID, b[0].Components[0].Allocations[0].ID)
	require.NotEqual(t, collectionpayment.ItemIDForInstallment(first.Installment.ID), collectionpayment.ItemIDForInstallment(second.Installment.ID))
	require.NotEqual(t, collectionpayment.ItemIDForInstallment(first.Installment.ID), a[0].Components[0].ID)
	require.NotEqual(t, a[0].Components[0].ID, a[0].Components[0].Allocations[0].ID)
}
