package contractuc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

func TestPointContractTermsRequireExactDecisionAndAnnex(t *testing.T) {
	source := model.PointCheckoutSource{
		SessionID: model.CheckoutSessionID{1}, CustomerID: model.CustomerID{2},
		EvaluationGeneration: 3, MerchantProfileID: model.MerchantProfileID{4},
		AcceptancePointID: model.MerchantAcceptancePointID{5}, PaymentLinkVersionID: model.MerchantPaymentLinkID{6},
	}
	master, annex := uuid.New(), uuid.New()
	binding := model.PointCheckoutDecisionSource{
		DecisionID: model.DecisionID{7}, Checkout: source, PlanVersionID: model.FinancingPlanVersionID{8},
		MasterConsentCommandID: master, AnnexConsentCommandID: annex,
	}
	limits := model.PointPurchaseLimits{Currency: model.IRRCurrency, MaxPurchaseAmountMinor: 5000, MaxRepaymentTenureMonths: 12, EnableInstallments: true, ProvisioningPolicy: model.AgreementPolicyRef{ID: "provisioning", Version: "1"}}
	offer := model.PointCheckoutOfferFreeze{
		AcceptedPurchaseLimits: limits, CurrentPurchaseLimits: limits,
		Source: source, PlanID: model.FinancingPlanID{9}, PlanVersionID: binding.PlanVersionID,
		PlanCode: "plan", InstallmentCount: 4, InitialPaymentRequired: true, Currency: "IRR",
		Annex: model.PointOfferAgreementFreeze{ID: model.AgreementID{10}, TemplateID: model.AgreementTemplateID{11}, TemplateVersion: 2},
	}
	evidence := agreementuc.PointCheckoutEvidence{
		Offer: offer, Legal: agreementuc.PointCheckoutLegalEvidence{MasterConsentCommandID: master, AnnexConsentCommandID: annex},
	}
	allocation := model.CheckoutDecisionAllocation{
		RequestedAmountMinor: 5000, CreditKind: model.PayInInstallmentsCreditKind,
		DecisionID: binding.DecisionID, CustomerID: source.CustomerID, MerchantProfileID: source.MerchantProfileID,
		PurchaseChannel: model.PaymentLinkPurchaseChannel, PurchaseSourceID: source.PaymentLinkVersionID.UUID(),
		FinancingPlanID: offer.PlanID, FinancingPlanVersionID: offer.PlanVersionID, FinancingPlanCode: offer.PlanCode,
		InstallmentCount: offer.InstallmentCount, InitialPaymentRequired: true, Currency: offer.Currency,
		AgreementID: offer.Annex.ID, AgreementTemplateID: offer.Annex.TemplateID, AgreementTemplateVersion: 2,
	}
	require.True(t, matchesPointContractTerms(binding, evidence, allocation))

	for name, edit := range map[string]func(*model.CheckoutDecisionAllocation){
		"rotated version":      func(a *model.CheckoutDecisionAllocation) { a.PurchaseSourceID = uuid.New() },
		"outlet substituted":   func(a *model.CheckoutDecisionAllocation) { id := model.MerchantOutletID{12}; a.MerchantOutletID = &id },
		"new plan version":     func(a *model.CheckoutDecisionAllocation) { a.FinancingPlanVersionID = model.FinancingPlanVersionID{13} },
		"different Annex":      func(a *model.CheckoutDecisionAllocation) { a.AgreementID = model.AgreementID{14} },
		"over accepted amount": func(a *model.CheckoutDecisionAllocation) { a.RequestedAmountMinor++ },
		"new template":         func(a *model.CheckoutDecisionAllocation) { a.AgreementTemplateVersion++ },
	} {
		t.Run(name, func(t *testing.T) {
			changed := allocation
			edit(&changed)
			require.False(t, matchesPointContractTerms(binding, evidence, changed))
		})
	}

	evidence.Legal.AnnexConsentCommandID = uuid.New()
	require.False(t, matchesPointContractTerms(binding, evidence, allocation))
}
