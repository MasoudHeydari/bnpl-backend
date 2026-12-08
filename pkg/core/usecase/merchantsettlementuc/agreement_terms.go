package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

type historicalAgreementCommission interface {
	HistoricalMerchantCommission(context.Context, repo.Queryer, policy.Ref) (merchantcommission.Evaluator, error)
}

// WithAgreementTerms connects settlement to the accepted agreement already
// pinned by the physical, online, or payment-link contract origination.
func (uc *UseCase) WithAgreementTerms(agreements repo.Agreement, historical historicalAgreementCommission) error {
	if agreements == nil || historical == nil {
		return errors.New("settlement requires agreements and historical commission evaluator")
	}

	uc.agreement, uc.historicalCommission = agreements, historical
	return nil
}

func (uc *UseCase) signedQuotePolicies(
	ctx context.Context, tx repo.Tx, contract model.Contract, quote ActivationQuote,
) (merchantcommission.Evaluation, policy.Ref, policy.Ref, error) {
	if uc.agreement == nil {
		// Constructor-only consumers that are not production wiring retain the
		// historical Phase 4 behavior; production always wires agreement terms.
		return uc.currentQuotePolicies(ctx, tx, quote, nil)
	}

	const op = "merchantsettlementuc.UseCase.signedQuotePolicies"
	agreementQ := uc.agreement.Tx(tx)
	agreement, err := agreementQ.GetByID(ctx, contract.AgreementID)
	if err != nil {
		return merchantcommission.Evaluation{}, policy.Ref{}, policy.Ref{}, fmt.Errorf("%s: read signed agreement: %w", op, err)

	}

	terms, err := agreement.MerchantTerms()
	if err != nil {

		return merchantcommission.Evaluation{}, policy.Ref{}, policy.Ref{}, cerr.Conflict(fmt.Errorf("%s: %w", op, err))
	}

	if agreement.MerchantProfileID == nil || *agreement.MerchantProfileID != contract.MerchantProfileID || terms.Currency != contract.Currency {
		return merchantcommission.Evaluation{}, policy.Ref{}, policy.Ref{}, cerr.Conflict(errors.New("signed merchant terms do not match the contract"))
	}

	for _, row := range terms.Rows {
		if row.PlanCode != quote.FinancingPlanCode || row.Channel != quote.PurchaseChannel {
			continue
		}

		// Dynamic policy is allowed inside signed bounds. If a later change or
		// withdrawal leaves those bounds, an existing obligation uses the
		// exact historical configuration accepted when its agreement was issued.
		rate, commissionRef, settlementRef, currentErr := uc.currentQuotePolicies(ctx, tx, quote, &row)
		if currentErr == nil {
			return rate, commissionRef, settlementRef, nil
		}

		return uc.issuedQuotePolicies(ctx, tx, quote, row)
	}

	return merchantcommission.Evaluation{}, policy.Ref{}, policy.Ref{}, cerr.Conflict(errors.New("contract plan or channel is outside its signed agreement"))
}

func (uc *UseCase) currentQuotePolicies(
	ctx context.Context, tx repo.Tx, quote ActivationQuote, signed *model.MerchantAgreementCommercialRow,
) (merchantcommission.Evaluation, policy.Ref, policy.Ref, error) {
	var absent = merchantcommission.Evaluation{}
	commission, commissionRef, err := uc.policies.CurrentMerchantCommission(ctx, tx, policymanagementuc.MerchantCommissionQuery{
		MerchantProfileID: quote.MerchantProfileID, PurchaseChannel: quote.PurchaseChannel, FinancingPlanCode: quote.FinancingPlanCode,
	})
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, err
	}

	rate, err := commission.Evaluate(quote.PurchaseChannel)
	if err != nil {

		return absent, policy.Ref{}, policy.Ref{}, cerr.ServiceUnavailable(err)
	}

	if rate.Currency != quote.Currency || rate.Channel != quote.PurchaseChannel {
		return absent, policy.Ref{}, policy.Ref{}, cerr.ServiceUnavailable(errors.New("merchant commission currency or channel does not match the contract"))
	}

	settlement, settlementRef, err := uc.policies.CurrentMerchantSettlement(ctx, tx, policymanagementuc.MerchantSettlementQuery{
		MerchantProfileID: quote.MerchantProfileID, FinancingPlanCode: quote.FinancingPlanCode,
	})
	if err != nil {

		return absent, policy.Ref{}, policy.Ref{}, err
	}

	if signed != nil {

		schedule, err := settlement.Evaluate(uc.clock.Now())
		if err != nil {
			return absent, policy.Ref{}, policy.Ref{}, err
		}

		if !signed.AllowsFinancialTerms(rate.RateBPS, policymanagementuc.SettlementAgreementTerms(schedule)) {
			return absent, policy.Ref{}, policy.Ref{}, cerr.Conflict(errors.New("current merchant policies exceed accepted limits"))
		}
	}

	return rate, commissionRef, settlementRef, nil
}

func (uc *UseCase) issuedQuotePolicies(
	ctx context.Context, tx repo.Tx, quote ActivationQuote, row model.MerchantAgreementCommercialRow,
) (merchantcommission.Evaluation, policy.Ref, policy.Ref, error) {
	var absent = merchantcommission.Evaluation{}

	commissionRef := policy.Ref(row.CommissionPolicy)
	settlementRef := policy.Ref(row.SettlementPolicy)
	commission, err := uc.historicalCommission.HistoricalMerchantCommission(ctx, tx, commissionRef)
	if err != nil {

		return absent, policy.Ref{}, policy.Ref{}, err
	}

	rate, err := commission.Evaluate(quote.PurchaseChannel)
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, err
	}

	settlement, err := uc.policies.HistoricalMerchantSettlement(ctx, tx, settlementRef)
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, err
	}

	schedule, err := settlement.Evaluate(uc.clock.Now())
	if err != nil {
		return absent, policy.Ref{}, policy.Ref{}, err
	}

	if rate.Currency != quote.Currency || rate.Channel != quote.PurchaseChannel ||
		rate.RateBPS != row.CommissionAtIssueBPS || !row.AllowsFinancialTerms(rate.RateBPS, policymanagementuc.SettlementAgreementTerms(schedule)) {
		return absent, policy.Ref{}, policy.Ref{}, cerr.Conflict(errors.New("historical policy does not match signed merchant terms"))
	}

	return rate, commissionRef, settlementRef, nil
}
