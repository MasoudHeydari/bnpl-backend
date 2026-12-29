package model

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func verifyPointOfferFreeze(t *testing.T, annex Agreement, check PointCommercialCheck) {
	t.Helper()

	source := PointCheckoutSource{
		SessionID: CheckoutSessionID{1}, CustomerID: CustomerID{1}, EvaluationGeneration: 1,
		MerchantProfileID: check.Point.MerchantProfileID, AcceptancePointID: check.Point.ID,
		PaymentLinkVersionID: MerchantPaymentLinkID{1},
	}
	_, err := annex.PreparePointCheckoutOffer(source, check)
	require.ErrorIs(t, err, ErrPointTermsNotCovered)

	check.Master.TemplateID, check.Master.TemplateVersion = AgreementTemplateID{1}, 3
	check.Master.DocumentSHA256 = strings.Repeat("a", 64)
	annex.TemplateID, annex.TemplateVersion = AgreementTemplateID{2}, 4
	annex.DocumentSHA256 = strings.Repeat("b", 64)

	frozen, err := annex.PreparePointCheckoutOffer(source, check)
	require.NoError(t, err)
	require.Equal(t, check.Master.ID, frozen.Master.ID)
	require.Equal(t, annex.ID, frozen.Annex.ID)
	require.Equal(t, check.Current.CommissionBPS, frozen.CommissionBPS)
	require.Equal(t, check.Plan.ID, frozen.PlanVersionID)
	require.True(t, frozen.SameEvidenceAs(frozen))
	require.True(t, frozen.AllowsPurchase(5000, PayInInstallmentsCreditKind))
	require.False(t, frozen.AllowsPurchase(5001, PayInInstallmentsCreditKind))
	higher := frozen
	higher.CurrentPurchaseLimits.MaxPurchaseAmountMinor = 6000
	require.False(t, higher.AllowsPurchase(5001, PayInInstallmentsCreditKind))
	lower := frozen
	lower.CurrentPurchaseLimits.MaxPurchaseAmountMinor = 4000
	require.True(t, lower.AllowsPurchase(4000, PayInInstallmentsCreditKind))
	require.False(t, lower.AllowsPurchase(4001, PayInInstallmentsCreditKind))
	require.False(t, frozen.AllowsPurchase(1000, PayNextMonthCreditKind))
	require.False(t, frozen.SameEvidenceAs(lower))
	require.False(t, PointCheckoutOfferFreeze{}.SameEvidenceAs(PointCheckoutOfferFreeze{}))

	for name, change := range map[string]func(*PointCheckoutOfferFreeze){
		"rotated link":    func(v *PointCheckoutOfferFreeze) { v.Source.PaymentLinkVersionID = MerchantPaymentLinkID{2} },
		"new evaluation":  func(v *PointCheckoutOfferFreeze) { v.Source.EvaluationGeneration++ },
		"other customer":  func(v *PointCheckoutOfferFreeze) { v.Source.CustomerID = CustomerID{2} },
		"another master":  func(v *PointCheckoutOfferFreeze) { v.Master.ID = AgreementID{3} },
		"changed annex":   func(v *PointCheckoutOfferFreeze) { v.Annex.DocumentSHA256 = strings.Repeat("c", 64) },
		"published plan":  func(v *PointCheckoutOfferFreeze) { v.PlanVersionID = FinancingPlanVersionID{2} },
		"settlement rule": func(v *PointCheckoutOfferFreeze) { v.SettlementPolicy.Version = "v3" },
	} {
		t.Run(name, func(t *testing.T) {
			current := frozen
			change(&current)
			require.False(t, frozen.SameEvidenceAs(current))
		})
	}

	sibling := source
	sibling.AcceptancePointID = MerchantAcceptancePointID{2}
	_, err = annex.PreparePointCheckoutOffer(sibling, check)
	require.ErrorIs(t, err, ErrPointTermsNotCovered)

	check.Current.SettlementSchedule = slices.Clone(check.Current.SettlementSchedule)
	aliased, err := annex.PreparePointCheckoutOffer(source, check)
	require.NoError(t, err)
	check.Current.SettlementSchedule[0].MonthOffset = 2
	require.Equal(t, 1, aliased.SettlementSchedule[0].MonthOffset)
}
