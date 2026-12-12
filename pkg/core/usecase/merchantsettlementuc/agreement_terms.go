package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

type frozenMerchantPolicies struct {
	rate       merchantcommission.Evaluation
	commission policy.Ref
	settlement policy.Ref
	schedule   []model.AgreementSettlementTerm
	evidence   json.RawMessage
}

func (uc *UseCase) signedQuotePolicies(
	ctx context.Context,
	tx repo.Tx,
	contract model.Contract,
	planID model.FinancingPlanID,
	quote ActivationQuote,
) (frozenMerchantPolicies, error) {
	const op = "merchantsettlementuc.UseCase.signedQuotePolicies"

	agreementQ := uc.agreement.Tx(tx)

	agreement, err := agreementQ.GetByID(ctx, contract.AgreementID)
	if err != nil {
		return frozenMerchantPolicies{}, fmt.Errorf("%s: read signed agreement: %w", op, err)
	}

	// Final merchant admission already checked current eligibility under
	// its lifecycle locks. Bind the policy selection to that signed identity.
	if agreement.GoverningSince == nil ||
		agreement.ID != contract.AgreementID ||
		agreement.TemplateID != contract.AgreementTemplateID ||
		agreement.TemplateVersion != contract.AgreementTemplateVersion ||
		agreement.MerchantProfileID == nil ||
		*agreement.MerchantProfileID != contract.MerchantProfileID {
		return frozenMerchantPolicies{}, cerr.Conflict(errors.New("signed merchant agreement does not match the contract"))
	}

	terms, err := agreement.MerchantTerms()
	if err != nil {
		return frozenMerchantPolicies{}, cerr.Conflict(fmt.Errorf("%s: read signed merchant terms: %w", op, err))
	}

	if terms.Currency != contract.Currency {
		return frozenMerchantPolicies{}, cerr.Conflict(errors.New("signed merchant currency does not match the contract"))
	}

	for _, row := range terms.Rows {
		if row.PlanID != planID || row.PlanCode != quote.FinancingPlanCode || row.Channel != quote.PurchaseChannel {
			continue
		}

		return uc.currentQuotePolicies(ctx, tx, quote, row)
	}

	return frozenMerchantPolicies{}, cerr.Conflict(errors.New("contract plan or channel is outside its signed agreement"))
}

func (uc *UseCase) currentQuotePolicies(
	ctx context.Context,
	tx repo.Tx,
	quote ActivationQuote,
	signed model.MerchantAgreementCommercialRow,
) (frozenMerchantPolicies, error) {
	const op = "merchantsettlementuc.UseCase.currentQuotePolicies"

	commission, commissionRef, commissionEvidence, err := uc.policies.CurrentMerchantCommissionWithEvidence(ctx, tx, policymanagementuc.MerchantCommissionQuery{
		MerchantProfileID: quote.MerchantProfileID,
		PurchaseChannel:   quote.PurchaseChannel,
		FinancingPlanCode: quote.FinancingPlanCode,
	})
	if err != nil {
		return frozenMerchantPolicies{}, fmt.Errorf("%s: resolve current commission: %w", op, err)
	}

	rate, err := commission.Evaluate(quote.PurchaseChannel)
	if err != nil {
		return frozenMerchantPolicies{}, cerr.ServiceUnavailable(fmt.Errorf("%s: evaluate current commission: %w", op, err))
	}

	if rate.Currency != quote.Currency || rate.Channel != quote.PurchaseChannel {
		return frozenMerchantPolicies{}, cerr.ServiceUnavailable(errors.New("merchant commission currency or channel does not match the contract"))
	}

	settlement, settlementRef, settlementEvidence, err := uc.policies.CurrentMerchantSettlementWithEvidence(ctx, tx, policymanagementuc.MerchantSettlementQuery{
		MerchantProfileID: quote.MerchantProfileID,
		FinancingPlanCode: quote.FinancingPlanCode,
	})
	if err != nil {
		return frozenMerchantPolicies{}, fmt.Errorf("%s: resolve current settlement: %w", op, err)
	}

	schedule, err := settlement.Evaluate(uc.clock.Now())
	if err != nil {
		return frozenMerchantPolicies{}, cerr.ServiceUnavailable(fmt.Errorf("%s: evaluate current settlement: %w", op, err))
	}

	relative := policymanagementuc.SettlementAgreementTerms(schedule)
	if !signed.AllowsFinancialTerms(rate.RateBPS, relative) {
		return frozenMerchantPolicies{}, cerr.Conflict(errors.New("current merchant policies exceed accepted limits"))
	}

	selectionEvidence, err := policymanagementuc.MarshalSelectionEvidence(commissionEvidence, settlementEvidence)
	if err != nil {
		return frozenMerchantPolicies{}, fmt.Errorf("%s: freeze selection evidence: %w", op, err)
	}

	return frozenMerchantPolicies{
		rate:       rate,
		commission: commissionRef,
		settlement: settlementRef,
		schedule:   relative,
		evidence:   selectionEvidence,
	}, nil
}
