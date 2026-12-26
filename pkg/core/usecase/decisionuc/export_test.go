package decisionuc

import (
	"context"

	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
)

// CheckoutFingerprintForTest exposes checkoutFingerprint for external package tests.
func CheckoutFingerprintForTest(
	uc *UseCase,
	checkoutKey string,
	externalSubjectID model.ExternalSubjectID,
	purchaseContext PurchaseContext,
	requestedAmountMinor uint64,
	currency string,
	policyID string,
	policyVersion string,
) (string, error) {
	return uc.checkoutFingerprint(
		checkoutKey,
		externalSubjectID,
		purchaseContext,
		requestedAmountMinor,
		currency,
		policyID,
		policyVersion,
	)
}

// AllowNewCheckoutReference is a Merchant Reference stub that admits new
// checkout for every outlet. Tests share it across the internal and external
// test packages.
type AllowNewCheckoutReference struct{}

func (AllowNewCheckoutReference) GetMerchant(
	_ context.Context,
	merchantID model.ExternalMerchantID,
) (extmerchant.MerchantRef, error) {
	return extmerchant.MerchantRef{
		MerchantID:           merchantID,
		ContractingSubjectID: agreementfixture.ContractingSubjectID,
		TradeName:            "test",
		CommercialStatus:     extmerchant.OperationalStatusActive,
		AggregateVersion:     1,
	}, nil
}

func (AllowNewCheckoutReference) GetOutlet(
	_ context.Context,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) (extmerchant.OutletRef, error) {
	return extmerchant.OutletRef{
		OutletID:         outletID,
		MerchantID:       merchantID,
		DisplayName:      "test",
		Status:           extmerchant.OperationalStatusActive,
		AggregateVersion: 1,
		Presences:        []model.OutletPresence{model.OutletPresencePhysical, model.OutletPresenceVirtual},
		Versions: extmerchant.ReferenceVersions{
			MerchantAggregateVersion: 1,
			OutletAggregateVersion:   1,
		},
	}, nil
}

func (AllowNewCheckoutReference) ListMerchantOutlets(
	context.Context,
	model.ExternalMerchantID,
	uint32,
	string,
) (extmerchant.ListOutletsResult, error) {
	return extmerchant.ListOutletsResult{}, nil
}

// Phase 3 eligibility stubs for decisionuc_test harnesses.

func StubMerchantFinancingEligibility() stubMerchantFinancingEligibility {
	return stubMerchantFinancingEligibility{}
}

func StubMerchantPurchaseChannelEligibility() stubMerchantPurchaseChannelEligibility {
	return stubMerchantPurchaseChannelEligibility{}
}

func StubFinancingPlanCatalog() *stubFinancingPlanCatalog {
	return newStubFinancingPlanCatalog()
}

func StubAgreementRepo() stubAgreement {
	return stubAgreement{}
}

// StubMerchantCooperationAgreementID is the stable agreement id returned by
// StubAgreementRepo for merchant_cooperation FindEffectiveForMerchant / GetByID.
func StubMerchantCooperationAgreementID() model.AgreementID {
	return stubMerchantCooperationAgreementID
}

// StubMerchantCooperationTemplateID is the template id evidence on the stub
// merchant_cooperation agreement.
func StubMerchantCooperationTemplateID() model.AgreementTemplateID {
	return stubMerchantCooperationTemplateID
}
