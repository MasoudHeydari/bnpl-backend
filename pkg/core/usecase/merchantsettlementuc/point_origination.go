package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// PointOriginationSources reads the exact decision source and current signed
// commercial terms using the transaction that creates the Contract.
type PointOriginationSources struct {
	Checkout   repo.CheckoutSessionPointTxQueryer
	Agreements *agreementuc.UseCase
	Annex      agreementuc.PointAnnexDraftSources
}

// FreezePointOriginationTx pins commission and settlement terms for the
// actual Acceptance Point. Callers must already hold the Checkout/source
// locks and have checked admission. This never dispatches to Financial Core.
func (uc *UseCase) FreezePointOriginationTx(
	ctx context.Context,
	tx repo.Tx,
	contract model.Contract,
	sources PointOriginationSources,
) error {
	const op = "merchantsettlementuc.UseCase.FreezePointOriginationTx"

	err := validateQuoteContract(contract)
	if err != nil {
		return err
	}

	if sources.Checkout == nil || sources.Agreements == nil {
		return cerr.InternalError(fmt.Errorf("%s: point commercial sources are required", op))
	}

	if contract.PointCheckoutSessionID == nil || contract.PointCheckoutSessionID.IsZero() ||
		contract.MerchantOutletID != nil || contract.PurchaseChannel != model.PaymentLinkPurchaseChannel {
		return cerr.Conflict(fmt.Errorf("%s: contract is not bound to a point checkout", op))
	}

	binding, err := sources.Checkout.GetPointCheckoutDecisionSource(ctx, contract.DecisionID)
	if err != nil {
		return err
	}

	if binding.DecisionID != contract.DecisionID || binding.Checkout.SessionID != *contract.PointCheckoutSessionID ||
		binding.Checkout.MerchantProfileID != contract.MerchantProfileID || binding.Checkout.CustomerID != contract.CustomerID ||
		binding.PlanVersionID != contract.FinancingPlanVersionID {
		return cerr.Conflict(fmt.Errorf("%s: frozen point decision does not match contract", op))
	}

	evidence, err := sources.Agreements.LockPointCheckoutEvidence(ctx, tx, sources.Checkout, sources.Annex, binding.Checkout)
	if err != nil {
		return err
	}

	offer := evidence.Offer
	if offer.Source != binding.Checkout || offer.PlanVersionID != binding.PlanVersionID ||
		offer.PlanCode != contract.FinancingPlanCode || offer.Currency != contract.Currency ||
		offer.Annex.ID != contract.AgreementID || offer.Annex.TemplateID != contract.AgreementTemplateID ||
		offer.Annex.TemplateVersion != contract.AgreementTemplateVersion ||
		!offer.AllowsPurchase(contract.RequestedAmountMinor, contract.CreditKind) ||
		evidence.Legal.MasterConsentCommandID != binding.MasterConsentCommandID ||
		evidence.Legal.AnnexConsentCommandID != binding.AnnexConsentCommandID {
		return cerr.Conflict(fmt.Errorf("%s: contract differs from exact plan or accepted point agreements", op))
	}

	terms, err := sources.Checkout.ReadLockedPointCheckoutTerms(ctx, binding.Checkout)
	if err != nil {
		return err
	}

	if terms.AmountMinor != contract.RequestedAmountMinor || terms.Currency != contract.Currency {
		return cerr.Conflict(fmt.Errorf("%s: contract amount or currency differs from checkout", op))
	}

	selection, err := pointOriginationQuoteEvidence(evidence.FinancialPolicies)
	if err != nil {
		return fmt.Errorf("%s: freeze point policy evidence: %w", op, err)
	}

	fee, err := model.ApplyBPS(contract.RequestedAmountMinor, offer.CommissionBPS)
	if err != nil {
		return fmt.Errorf("%s: apply point commission rate: %w", op, err)
	}

	return uc.pinOriginationQuote(ctx, tx, ActivationQuote{
		assessed: true, ContractID: contract.ID, MerchantProfileID: contract.MerchantProfileID,
		AgreementID: contract.AgreementID, PurchaseChannel: contract.PurchaseChannel,
		FinancingPlanCode: contract.FinancingPlanCode, Currency: contract.Currency,
		GrossAmountMinor: contract.RequestedAmountMinor, CommissionRateBPS: offer.CommissionBPS,
		CommissionAmountMinor: fee, CommissionUsedDefault: offer.CommissionUsedDefault,
		CommissionPolicy: policy.Ref{ID: offer.CommissionPolicy.ID, Version: offer.CommissionPolicy.Version},
		SettlementPolicy: policy.Ref{ID: offer.SettlementPolicy.ID, Version: offer.SettlementPolicy.Version},
		relativeSchedule: slices.Clone(offer.SettlementSchedule), selectionEvidence: selection,
	})
}

// pointOriginationQuoteEvidence preserves the existing exact two-family quote
// contract. Purchase-limit policy is a separate admission authority and is
// retained with the Point decision and activation, not as a settlement quote.
func pointOriginationQuoteEvidence(inputs []policymanagementuc.EvidenceInput) (json.RawMessage, error) {
	const op = "merchantsettlementuc.pointOriginationQuoteEvidence"
	var commission, settlement *policymanagementuc.EvidenceInput
	for _, input := range inputs {
		switch input.Family {
		case merchantcommission.FamilyCode:
			if commission != nil {
				return nil, cerr.Conflict(fmt.Errorf("%s: duplicate commission policy evidence", op))
			}

			commission = &input
		case merchantsettlement.FamilyCode:
			if settlement != nil {
				return nil, cerr.Conflict(fmt.Errorf("%s: duplicate settlement policy evidence", op))
			}

			settlement = &input
		}
	}

	if commission == nil || settlement == nil {
		return nil, cerr.Conflict(fmt.Errorf("%s: exact commission and settlement policy evidence required", op))
	}

	return policymanagementuc.MarshalSelectionEvidence(*commission, *settlement)
}
