package decisionuc

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// InstallmentOffer is the persisted installment schedule attached to an
// approved or partially approved checkout decision. For policies anchored to
// contract activation, due dates are provisional until successful activation;
// installment economics remain fixed.
type InstallmentOffer struct {
	// InstallmentCount is the number of installments in the schedule.
	InstallmentCount int
	// PayableNowAmountMinor is the amount payable immediately in minor currency units.
	PayableNowAmountMinor uint64
	// TotalPayableAmountMinor is the total payable amount in minor currency units.
	TotalPayableAmountMinor uint64
	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency
	// ExpiresAt is when the offer, session, or limit expires.
	ExpiresAt time.Time
	// Installments lists the installment views or records.
	Installments []model.Installment
	// InstallmentCharges lists the installment charge records.
	InstallmentCharges []model.InstallmentCharge
}

// ProjectCheckoutPresentation rebuilds installment-offer economics and the
// checkout action from persisted allocation and schedule data using the
// Decision's checkout policy. Hosted GET uses this so it never invents
// financed/upfront amounts from installment totals.
func ProjectCheckoutPresentation(
	selectedPolicy checkout.Policy,
	allocation model.CheckoutDecisionAllocation,
	installments []model.Installment,
	charges []model.InstallmentCharge,
) (InstallmentOffer, CheckoutAction, error) {
	return buildCheckoutPresentation(selectedPolicy, allocation, installments, charges)
}

func buildCheckoutPresentation(
	selectedPolicy checkout.Policy,
	allocation model.CheckoutDecisionAllocation,
	installments []model.Installment,
	charges []model.InstallmentCharge,
) (InstallmentOffer, CheckoutAction, error) {
	const op = "decisionuc.buildCheckoutPresentation"
	if err := model.ValidateCashObligations(installments, charges); err != nil {
		return InstallmentOffer{}, CheckoutAction{}, err
	}

	totalPayable, err := totalPayableAmountMinor(installments)
	if err != nil {
		return InstallmentOffer{}, CheckoutAction{}, err
	}

	first, ok := firstInstallment(installments)
	if !ok {
		return InstallmentOffer{}, CheckoutAction{}, fmt.Errorf("%s: approved offer has no first installment", op)
	}

	plan, err := selectedPolicy.BuildContractPlan(checkout.ContractPlanInput{
		RequestedAmountMinor:                 allocation.RequestedAmountMinor,
		FinancedAmountMinor:                  allocation.ApprovedFinancedAmountMinor,
		UpfrontAmountMinor:                   allocation.UpfrontAmountMinor,
		FirstInstallmentPrincipalAmountMinor: first.PrincipalAmountMinor,
		FirstInstallmentBaseFeeAmountMinor:   first.BaseFeeAmountMinor,
		FirstInstallmentTotalAmountMinor:     first.TotalAmountMinor,
	})
	if err != nil {
		return InstallmentOffer{}, CheckoutAction{}, fmt.Errorf("%s: build contract plan: %w", op, err)
	}

	action, err := checkoutActionFromContractPlan(plan)
	if err != nil {
		return InstallmentOffer{}, CheckoutAction{}, err
	}

	return InstallmentOffer{
		InstallmentCount:        allocation.InstallmentCount,
		PayableNowAmountMinor:   plan.InitialPaymentAmountMinor,
		TotalPayableAmountMinor: totalPayable,
		Currency:                allocation.Currency,
		ExpiresAt:               allocation.ExpiresAt,
		Installments:            installments,
		InstallmentCharges:      charges,
	}, action, nil
}

func firstInstallment(installments []model.Installment) (model.Installment, bool) {
	for _, installment := range installments {
		if installment.InstallmentOrder == 1 {
			return installment, true
		}
	}

	return model.Installment{}, false
}

func totalPayableAmountMinor(installments []model.Installment) (uint64, error) {
	var total uint64
	for _, installment := range installments {
		sum, err := model.AddAmountMinor(total, installment.TotalAmountMinor)
		if err != nil {
			return 0, err
		}

		total = sum
	}

	return total, nil
}

func installmentIDs(installments []model.Installment) []model.InstallmentID {
	if len(installments) == 0 {
		return nil
	}

	ids := make([]model.InstallmentID, len(installments))
	for i := range installments {
		ids[i] = installments[i].ID
	}

	return ids
}

func (uc *UseCase) loadPersistedInstallmentOffer(
	ctx context.Context, tx repo.Tx,
	installmentQ repo.InstallmentTxQueryer,
	installmentChargeQ repo.InstallmentChargeTxQueryer,
	allocation model.CheckoutDecisionAllocation,
	decision model.Decision,
) (*InstallmentOffer, *CheckoutAction, error) {
	installments, err := installmentQ.ListByDecisionID(ctx, decision.ID)
	if err != nil {
		return nil, nil, err
	}

	if len(installments) == 0 {
		return nil, nil, nil
	}

	charges, err := installmentChargeQ.ListByInstallmentIDs(ctx, installmentIDs(installments))
	if err != nil {
		return nil, nil, err
	}

	if err = validatePersistedOffer(allocation, decision, installments, charges); err != nil {
		return nil, nil, err
	}

	selectedPolicy, err := uc.resolveCheckoutDecisionPolicy(ctx, tx, decision)
	if err != nil {
		return nil, nil, err
	}

	offer, action, err := buildCheckoutPresentation(selectedPolicy, allocation, installments, charges)
	if err != nil {
		return nil, nil, err
	}

	return &offer, &action, nil
}

// createApprovedDecisionInstallments persists offered installments and charges
// for an approved or partially approved checkout decision inside the caller's
// transaction. Calculation uses the same checkout policy schedule builder that
// previously lived only in a standalone installment-offer use case.
func (uc *UseCase) createApprovedDecisionInstallments(
	ctx context.Context, tx repo.Tx,
	selectedPolicy checkout.Policy,
	installmentQ repo.InstallmentTxQueryer,
	installmentChargeQ repo.InstallmentChargeTxQueryer,
	allocation model.CheckoutDecisionAllocation,
	decision model.Decision,
	creditOwnerID model.CreditOwnerID,
	now time.Time,
) (InstallmentOffer, CheckoutAction, []policymanagementuc.EvidenceInput, error) {
	const op = "decisionuc.UseCase.createApprovedDecisionInstallments"

	if err := model.ValidateFinancingPlanCode(allocation.FinancingPlanCode); err != nil {
		return InstallmentOffer{}, CheckoutAction{}, nil, fmt.Errorf(
			"%s: frozen financing_plan_code on allocation: %w",
			op,
			err,
		)
	}

	fees, err := uc.managedRuntime.CurrentCustomerFinancingFees(
		ctx,
		tx,
		policymanagementuc.CustomerFinancingFeeQuery{
			CreditOwnerID:     creditOwnerID,
			MerchantProfileID: allocation.MerchantProfileID,
			FinancingPlanCode: allocation.FinancingPlanCode,
			InstallmentCount:  allocation.InstallmentCount,
		},
	)
	if err != nil {
		return InstallmentOffer{}, CheckoutAction{}, nil, fmt.Errorf("%s: resolve customer financing fee: %w", op, err)
	}

	scheduleResult, err := selectedPolicy.BuildInstallmentSchedule(
		checkout.ScheduleInput{
			Now:                 now,
			FinancedAmountMinor: allocation.ApprovedFinancedAmountMinor,
			UpfrontAmountMinor:  allocation.UpfrontAmountMinor,
			InstallmentCount:    allocation.InstallmentCount,
			BaseFee:             fees.BaseFee,
		},
	)
	if err != nil {
		return InstallmentOffer{}, CheckoutAction{}, nil, err
	}

	if err = validateOfferedInstallmentSchedule(
		allocation.InstallmentCount,
		allocation.ApprovedFinancedAmountMinor,
		allocation.Currency,
		scheduleResult.Installments,
	); err != nil {
		return InstallmentOffer{}, CheckoutAction{}, nil, err
	}

	installments, charges, collectionsEvidence, err := uc.persistOfferedInstallments(
		ctx,
		tx,
		installmentQ,
		installmentChargeQ,
		allocation,
		decision,
		selectedPolicy,
		scheduleResult.Installments,
		fees,
		now,
	)
	if err != nil {
		return InstallmentOffer{}, CheckoutAction{}, nil, err
	}

	offer, action, err := buildCheckoutPresentation(selectedPolicy, allocation, installments, charges)
	if err != nil {
		return InstallmentOffer{}, CheckoutAction{}, nil, err
	}

	evidence := make([]policymanagementuc.EvidenceInput, 0, len(scheduleResult.Installments)+1)
	for _, draft := range scheduleResult.Installments {
		fee, ok := fees.Evaluation(draft.Order)
		if !ok {
			return InstallmentOffer{}, CheckoutAction{}, nil, fmt.Errorf("%s: installment fee evidence missing for order %d", op, draft.Order)
		}

		fee.Evidence.Facts["principal_amount_minor"] = draft.PrincipalAmountMinor
		fee.Evidence.Facts["fee_amount_minor"] = draft.BaseFeeAmountMinor
		evidence = append(evidence, fee.Evidence)
	}

	return offer, action, append(evidence, collectionsEvidence), nil
}

func (uc *UseCase) persistOfferedInstallments(
	ctx context.Context, tx repo.Tx,
	installmentQ repo.InstallmentTxQueryer,
	installmentChargeQ repo.InstallmentChargeTxQueryer,
	allocation model.CheckoutDecisionAllocation,
	decision model.Decision,
	selectedPolicy checkout.Policy,
	drafts []checkout.InstallmentDraft,
	fees policymanagementuc.CustomerFinancingFees,
	now time.Time,
) ([]model.Installment, []model.InstallmentCharge, policymanagementuc.EvidenceInput, error) {
	const op = "decisionuc.UseCase.persistOfferedInstallments"

	installments := make([]model.Installment, 0, len(drafts))
	allCharges := make([]model.InstallmentCharge, 0)

	// Stamp the effective Collections rule onto every obligation so
	// later assessment never silently adopts a newer rule.
	collectionsRule, provenance, err := uc.managedRuntime.CurrentCollectionsWithEvidence(ctx, tx, uc.clock.BusinessLocation())
	if err != nil {
		return nil, nil, policymanagementuc.EvidenceInput{}, err
	}

	for _, draft := range drafts {
		row, err := installmentQ.Create(
			ctx,
			decision.ID,
			nil,
			allocation.CustomerID,
			allocation.MerchantProfileID,
			allocation.MerchantOutletID,
			draft.Order,
			allocation.Currency,
			draft.PrincipalAmountMinor,
			draft.UpfrontAmountMinor,
			draft.BaseFeeAmountMinor,
			draft.TotalAmountMinor,
			draft.DueAt,
			selectedPolicy.Terms().Repayment.GracePeriodDays,
			collectionsRule.ID(),
			collectionsRule.Version(),
			collectionsRule.DefaultAfterDays(),
			model.OfferedInstallmentStatus,
			0,
			nil,
			now,
			now,
		)
		if err != nil {
			return nil, nil, policymanagementuc.EvidenceInput{}, err
		}

		installments = append(installments, row)

		// bnpl_fee is created for every installment with a positive customer
		// financing fee, including installment #1. Charge policy identity stays
		// the Decision's checkout policy (persisted-offer invariant); the fee
		// policy evidence lives in metadata.
		if draft.BaseFeeAmountMinor == 0 {
			continue
		}

		feeMetadata, metadataErr := customerFinancingFeeChargeMetadata(fees, draft)
		if metadataErr != nil {
			return nil, nil, policymanagementuc.EvidenceInput{}, fmt.Errorf("%s: installment %d fee metadata: %w", op, draft.Order, metadataErr)
		}

		charge, chargeErr := installmentChargeQ.Create(
			ctx,
			row.ID,
			model.BNPLFeeInstallmentChargeType,
			model.OfferedInstallmentChargeStatus,
			draft.BaseFeeAmountMinor,
			allocation.Currency,
			model.CustomerInstallmentChargePayerType,
			model.PlatformInstallmentChargeRecipientType,
			decision.PolicyID,
			decision.PolicyVersion,
			now,
			&draft.DueAt,
			nil,
			feeMetadata,
			now,
			now,
		)
		if chargeErr != nil {
			return nil, nil, policymanagementuc.EvidenceInput{}, chargeErr
		}

		allCharges = append(allCharges, charge)
	}

	provenance.Facts = map[string]any{"default_after_days": collectionsRule.DefaultAfterDays(), "installment_count": len(drafts)}
	return installments, allCharges, provenance, nil
}

// customerFinancingFeeChargeMetadata records which customer_financing_fee
// assignment produced a bnpl_fee charge. The fee base is installment principal
// only; upfront cash and merchant commission are never fee inputs.
func customerFinancingFeeChargeMetadata(
	fees policymanagementuc.CustomerFinancingFees,
	draft checkout.InstallmentDraft,
) (json.RawMessage, error) {
	const op = "decisionuc.customerFinancingFeeChargeMetadata"

	evaluation, ok := fees.Evaluation(draft.Order)
	if !ok {
		return nil, fmt.Errorf("%s: installment order %d has no fee evaluation", op, draft.Order)
	}

	raw, err := json.Marshal(struct {
		Source                 string `json:"source"`
		FeePolicyID            string `json:"fee_policy_id,omitempty"`
		FeePolicyVersion       string `json:"fee_policy_version,omitempty"`
		InstallmentOrder       int    `json:"installment_order"`
		RateBPS                int    `json:"rate_bps"`
		FeeBasePrincipalMinor  uint64 `json:"fee_base_principal_minor"`
		FeeBaseExcludesUpfront bool   `json:"fee_base_excludes_upfront"`
	}{
		Source:                 "customer_financing_fee",
		FeePolicyID:            evaluation.PolicyRef.ID,
		FeePolicyVersion:       evaluation.PolicyRef.Version,
		InstallmentOrder:       draft.Order,
		RateBPS:                int(evaluation.RateBPS),
		FeeBasePrincipalMinor:  draft.PrincipalAmountMinor,
		FeeBaseExcludesUpfront: true,
	})
	if err != nil {
		return nil, fmt.Errorf("%s: marshal: %w", op, err)
	}

	return raw, nil
}

func outcomeCreatesInstallmentOffer(outcome model.DecisionOutcome) bool {
	switch outcome {
	case model.ApprovedDecisionOutcome, model.ConditionalDecisionOutcome:
		return true

	default:
		return false
	}
}
