package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

var errCurrentPolicyOutsideSignedTerms = errors.New("current merchant policies exceed accepted limits")

func (uc *UseCase) signedQuotePolicies(
	ctx context.Context,
	tx repo.Tx,
	contract model.Contract,
	planID model.FinancingPlanID,
	quote ActivationQuote,
) (merchantcommission.Evaluation, policy.Ref, policy.Ref, error) {
	const op = "merchantsettlementuc.UseCase.signedQuotePolicies"

	var absent merchantcommission.Evaluation

	agreementQ := uc.agreement.Tx(tx)

	agreement, err := agreementQ.GetByID(ctx, contract.AgreementID)
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, fmt.Errorf("%s: read signed agreement: %w", op, err)
	}

	// Only an agreement that governed after acceptance can back an
	// obligation. Later expiry, suspension or replacement does not erase
	// that immutable marker or the original signed document and terms.
	if agreement.GoverningSince == nil ||
		agreement.ID != contract.AgreementID ||
		agreement.TemplateID != contract.AgreementTemplateID ||
		agreement.TemplateVersion != contract.AgreementTemplateVersion ||
		agreement.MerchantProfileID == nil ||
		*agreement.MerchantProfileID != contract.MerchantProfileID {
		return absent, policy.Ref{}, policy.Ref{}, cerr.Conflict(errors.New("signed merchant agreement does not match the contract"))
	}

	terms, err := agreement.MerchantTerms()
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, cerr.Conflict(fmt.Errorf("%s: read signed merchant terms: %w", op, err))
	}

	if terms.Currency != contract.Currency {
		return absent, policy.Ref{}, policy.Ref{}, cerr.Conflict(errors.New("signed merchant currency does not match the contract"))
	}

	for _, row := range terms.Rows {
		if row.PlanID != planID || row.PlanCode != quote.FinancingPlanCode || row.Channel != quote.PurchaseChannel {
			continue
		}

		rate, commissionRef, settlementRef, currentErr := uc.currentQuotePolicies(ctx, tx, quote, row)
		if currentErr == nil {
			return rate, commissionRef, settlementRef, nil
		}

		// An explicitly withdrawn/denied assignment or a change outside the
		// signed limits is not a technical failure. Existing obligations use
		// the precise terms signed at issue in these cases, never the latest
		// historical version and never a fallback on an infrastructure error.
		if errors.Is(currentErr, dynamicpolicy.ErrNotConfigured) ||
			errors.Is(currentErr, dynamicpolicy.ErrDenied) ||
			errors.Is(currentErr, errCurrentPolicyOutsideSignedTerms) {
			return uc.issuedQuotePolicies(ctx, tx, quote, row)
		}

		return absent, policy.Ref{}, policy.Ref{}, currentErr
	}

	return absent, policy.Ref{}, policy.Ref{}, cerr.Conflict(errors.New("contract plan or channel is outside its signed agreement"))
}

func (uc *UseCase) currentQuotePolicies(
	ctx context.Context,
	tx repo.Tx,
	quote ActivationQuote,
	signed model.MerchantAgreementCommercialRow,
) (merchantcommission.Evaluation, policy.Ref, policy.Ref, error) {
	const op = "merchantsettlementuc.UseCase.currentQuotePolicies"

	var absent merchantcommission.Evaluation

	commission, commissionRef, err := uc.policies.CurrentMerchantCommission(ctx, tx, policymanagementuc.MerchantCommissionQuery{
		MerchantProfileID: quote.MerchantProfileID,
		PurchaseChannel:   quote.PurchaseChannel,
		FinancingPlanCode: quote.FinancingPlanCode,
	})
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, fmt.Errorf("%s: resolve current commission: %w", op, err)
	}

	rate, err := commission.Evaluate(quote.PurchaseChannel)
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, cerr.ServiceUnavailable(fmt.Errorf("%s: evaluate current commission: %w", op, err))
	}

	if rate.Currency != quote.Currency || rate.Channel != quote.PurchaseChannel {
		return absent, policy.Ref{}, policy.Ref{}, cerr.ServiceUnavailable(errors.New("merchant commission currency or channel does not match the contract"))
	}

	settlement, settlementRef, err := uc.policies.CurrentMerchantSettlement(ctx, tx, policymanagementuc.MerchantSettlementQuery{
		MerchantProfileID: quote.MerchantProfileID,
		FinancingPlanCode: quote.FinancingPlanCode,
	})
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, fmt.Errorf("%s: resolve current settlement: %w", op, err)
	}

	schedule, err := settlement.Evaluate(uc.clock.Now())
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, cerr.ServiceUnavailable(fmt.Errorf("%s: evaluate current settlement: %w", op, err))
	}

	if !signed.AllowsFinancialTerms(rate.RateBPS, policymanagementuc.SettlementAgreementTerms(schedule)) {
		return absent, policy.Ref{}, policy.Ref{}, errCurrentPolicyOutsideSignedTerms
	}

	return rate, commissionRef, settlementRef, nil
}

func (uc *UseCase) issuedQuotePolicies(
	ctx context.Context,
	tx repo.Tx,
	quote ActivationQuote,
	row model.MerchantAgreementCommercialRow,
) (merchantcommission.Evaluation, policy.Ref, policy.Ref, error) {
	const op = "merchantsettlementuc.UseCase.issuedQuotePolicies"

	var absent merchantcommission.Evaluation

	commissionRef := policy.Ref(row.CommissionPolicy)
	settlementRef := policy.Ref(row.SettlementPolicy)

	commission, err := uc.historicalCommission.HistoricalMerchantCommission(ctx, tx, commissionRef)
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, cerr.ServiceUnavailable(fmt.Errorf("%s: load signed historical commission: %w", op, err))
	}

	rate, err := commission.Evaluate(quote.PurchaseChannel)
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, cerr.ServiceUnavailable(fmt.Errorf("%s: evaluate signed historical commission: %w", op, err))
	}

	settlement, err := uc.historicalSettlement.HistoricalMerchantSettlement(ctx, tx, settlementRef)
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, cerr.ServiceUnavailable(fmt.Errorf("%s: load signed historical settlement: %w", op, err))
	}

	schedule, err := settlement.Evaluate(uc.clock.Now())
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, cerr.ServiceUnavailable(fmt.Errorf("%s: evaluate signed historical settlement: %w", op, err))
	}

	if rate.Currency != quote.Currency || rate.Channel != quote.PurchaseChannel ||
		rate.RateBPS != row.CommissionAtIssueBPS || !row.AllowsFinancialTerms(rate.RateBPS, policymanagementuc.SettlementAgreementTerms(schedule)) {
		return absent, policy.Ref{}, policy.Ref{}, cerr.Conflict(errors.New("historical policy does not match signed merchant terms"))
	}

	return rate, commissionRef, settlementRef, nil
}
