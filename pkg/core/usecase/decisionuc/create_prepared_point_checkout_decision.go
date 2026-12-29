package decisionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreatePreparedPointCheckoutDecision records the evaluated result and its
// exact source together. It must be called only from trusted checkout code.
// A Decision (even an approval) neither opens checkout nor reserves credit.
func (uc *UseCase) CreatePreparedPointCheckoutDecision(
	ctx context.Context,
	sources PointEvaluationSources,
	input PointEvaluationInput,
) (CreateOutput, error) {
	const op = "decisionuc.UseCase.CreatePreparedPointCheckoutDecision"

	err := validatePointEvaluationInput(op, sources, input)
	if err != nil {
		return CreateOutput{}, err
	}

	uc.observer.EvaluationStarted(ctx, input.Subject)

	var result CreateOutput
	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					output, err := uc.createPointDecisionTx(ctx, tx, sources, input)
					if err != nil {
						return err
					}

					result = output

					return nil
				},
			)
		},
	)
	if err != nil {
		return CreateOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	if result.Result == CreateResultCreated {
		uc.businessMetrics.CheckoutDecisionCreated(ctx, string(result.Decision.Outcome))
		uc.observeCreated(ctx, result)
	} else {
		uc.observer.DecisionReplayed(ctx, result.Decision.ID, result.Decision.Outcome)
	}

	return result, nil
}

func (uc *UseCase) createPointDecisionTx(
	ctx context.Context,
	tx repo.Tx,
	sources PointEvaluationSources,
	input PointEvaluationInput,
) (CreateOutput, error) {
	buyer, err := uc.lockVerifiedPointBuyer(ctx, tx, input)
	if err != nil {
		return CreateOutput{}, err
	}

	checkoutsQ := sources.Checkout.Tx(tx)
	pointQ, ok := checkoutsQ.(repo.CheckoutSessionPointTxQueryer)
	if !ok {
		return CreateOutput{}, fmt.Errorf("point decision storage unavailable")
	}

	id, err := pointQ.LockBoundPointCheckoutDecision(ctx, input.Source)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return CreateOutput{}, cerr.Conflict(fmt.Errorf("point checkout evaluation generation changed"))
		}
		return CreateOutput{}, err
	}

	// Every explicit public choice consumes its observed generation, including
	// the first selection. A second concurrent different choice with the same
	// client generation cannot supersede the first without seeing its result.
	if input.Selection.IsValid() {
		change := id.IsZero()
		if !id.IsZero() {
			bound, err := pointQ.GetPointCheckoutDecisionSource(ctx, id)
			if err != nil {
				return CreateOutput{}, err
			}
			change = bound.PlanVersionID != input.Selection.PlanVersionID
		}
		if change {
			selector, ok := pointQ.(repo.PointCheckoutPlanSelectionTxQueryer)
			if !ok {
				return CreateOutput{}, cerr.ServiceUnavailable(fmt.Errorf("point selection storage unavailable"))
			}
			input.Source, err = selector.SupersedePointCheckoutSelection(ctx, input.Source, input.Selection.PlanVersionID)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return CreateOutput{}, cerr.Conflict(fmt.Errorf("point selection can no longer change"))
			}
			if err != nil {
				return CreateOutput{}, err
			}
			id = model.DecisionID{}
		}
	}

	// Replay of a previously recorded result is not a new evaluation. It
	// must not depend on today's plan, active sales channel, or credit cap.
	source := input.Source
	canonical := CreateInput{
		CheckoutKey:       fmt.Sprintf("point-checkout:%s:%d", source.SessionID, source.EvaluationGeneration),
		CreditKind:        input.Kind,
		ExternalSubjectID: input.Subject,
		PurchaseContext: PurchaseContext{
			Channel: model.PaymentLinkPurchaseChannel, pointLinkVersion: source.PaymentLinkVersionID,
		},
	}
	if !id.IsZero() {
		return uc.loadBoundPointDecision(ctx, tx, input, canonical, id)
	}

	state := pointDecisionEvaluationState{recordDecision: true}
	evaluation, err := uc.evaluateLockedPointCheckout(
		ctx,
		tx,
		sources,
		input,
		buyer,
		pointQ,
		&state,
	)
	if err != nil {
		return CreateOutput{}, err
	}

	canonical.Currency = state.Terms.Currency
	canonical.RequestedAmountMinor = state.Terms.AmountMinor
	annex := state.Legal.Offer.Annex
	canonical.pointAgreement = &model.CheckoutAgreementFreeze{
		AgreementID: annex.ID, AgreementTemplateID: annex.TemplateID,
		AgreementTemplateVersion: annex.TemplateVersion,
	}
	canonical.pointPolicyEvidence = state.Legal.FinancialPolicies
	fingerprint, err := uc.pointDecisionFingerprint(input.Source, canonical, evaluation.Plan.FinancingPlanVersionID)
	if err != nil {
		return CreateOutput{}, err
	}

	result, err := uc.persistPointDecision(
		ctx,
		tx,
		input.Source,
		buyer,
		canonical,
		fingerprint,
		evaluation,
		state,
	)
	if err != nil {
		return CreateOutput{}, err
	}

	binding := model.PointCheckoutDecisionSource{
		DecisionID: result.Decision.ID, Checkout: source, PlanVersionID: evaluation.Plan.FinancingPlanVersionID,
		MasterConsentCommandID: state.Legal.Legal.MasterConsentCommandID,
		AnnexConsentCommandID:  state.Legal.Legal.AnnexConsentCommandID,
	}
	err = pointQ.BindPointCheckoutDecision(ctx, binding)
	if err != nil {
		return CreateOutput{}, err
	}

	err = pointQ.AttachPointCheckoutDecision(ctx, binding)
	if err != nil {
		return CreateOutput{}, err
	}

	result.PurchaseContext = canonical.PurchaseContext

	return result, nil
}

func (uc *UseCase) pointDecisionFingerprint(source model.PointCheckoutSource, input CreateInput, version model.FinancingPlanVersionID) (string, error) {
	raw := fmt.Sprintf(
		"point-checkout-decision:v2:%s|%s|%s|%s|%s|%s|%s|%d|%s",
		input.CheckoutKey,
		input.ExternalSubjectID,
		source.CustomerID,
		source.AcceptancePointID,
		source.PaymentLinkVersionID,
		input.CreditKind,
		version,
		input.RequestedAmountMinor,
		input.Currency,
	)
	return uc.generateFingerprint([]byte(raw))
}

func (uc *UseCase) loadBoundPointDecision(
	ctx context.Context,
	tx repo.Tx,
	input PointEvaluationInput,
	canonical CreateInput,
	id model.DecisionID,
) (CreateOutput, error) {
	decisionsQ := uc.decision.Tx(tx)
	decision, err := decisionsQ.GetByID(ctx, id)
	if err != nil {
		return CreateOutput{}, err
	}

	allocationsQ := uc.checkoutDecisionAllocation.Tx(tx)
	allocation, err := allocationsQ.GetByDecisionID(ctx, id)
	if err != nil {
		return CreateOutput{}, err
	}

	if decision.IdempotencyKey != canonical.CheckoutKey || allocation.CheckoutKey != canonical.CheckoutKey ||
		allocation.CreditKind != input.Kind || (input.Selection.IsValid() && allocation.FinancingPlanVersionID != input.Selection.PlanVersionID) || allocation.CustomerID != input.Source.CustomerID ||
		allocation.MerchantProfileID != input.Source.MerchantProfileID || allocation.MerchantOutletID != nil ||
		allocation.PurchaseChannel != model.PaymentLinkPurchaseChannel || allocation.PurchaseSourceID != input.Source.PaymentLinkVersionID.UUID() {
		return CreateOutput{}, idempotencyConflictError(fmt.Errorf("bound point decision belongs to different checkout inputs"))
	}

	canonical.Currency = allocation.Currency
	canonical.RequestedAmountMinor = allocation.RequestedAmountMinor
	fingerprint, err := uc.pointDecisionFingerprint(input.Source, canonical, allocation.FinancingPlanVersionID)
	if err != nil {
		return CreateOutput{}, err
	}

	if decision.IdempotencyFingerprint != fingerprint {
		return CreateOutput{}, idempotencyConflictError(fmt.Errorf("bound point decision fingerprint differs"))
	}

	installmentsQ := uc.installment.Tx(tx)
	chargesQ := uc.installmentCharge.Tx(tx)
	output, err := uc.outputFromExistingDecision(
		ctx,
		tx,
		allocationsQ,
		installmentsQ,
		chargesQ,
		decision,
		canonical,
	)
	if err != nil {
		return CreateOutput{}, err
	}

	output.PurchaseContext = canonical.PurchaseContext

	return output, nil
}

func (uc *UseCase) persistPointDecision(
	ctx context.Context,
	tx repo.Tx,
	source model.PointCheckoutSource,
	buyer model.CustomerProfile,
	input CreateInput,
	fingerprint string,
	evaluation PointEvaluation,
	state pointDecisionEvaluationState,
) (CreateOutput, error) {
	facts := checkoutDecisionAuditFacts{
		ExternalSubjectID: buyer.ExternalSubjectID, CustomerID: buyer.ID, MerchantProfileID: state.Merchant.ID,
		ExternalMerchantID: state.Merchant.ExternalMerchantID, PurchaseChannel: model.PaymentLinkPurchaseChannel,
		PurchaseSourceID: source.PaymentLinkVersionID.UUID(), AcceptancePointID: source.AcceptancePointID,
	}
	decisionsQ := uc.decision.Tx(tx)
	allocationsQ := uc.checkoutDecisionAllocation.Tx(tx)
	outboxQ := uc.outbox.Tx(tx)
	count := state.Policy.Terms().InstallmentCount
	now := uc.clock.Now().UTC()
	var output CreateOutput
	if evaluation.Eligibility.Outcome == model.DeniedDecisionOutcome {
		err := uc.persistCheckoutDecision(
			ctx,
			tx,
			decisionsQ,
			allocationsQ,
			outboxQ,
			input,
			buyer.ID,
			state.Merchant.ID,
			nil,
			fingerprint,
			state.Policy,
			evaluation.Eligibility,
			evaluation.Financing.AvailableCreditMinor,
			count,
			evaluation.Plan,
			state.Resolution.Evidence,
			state.CreditHistory,
			facts,
			now,
			&output,
		)
		return output, err
	}

	installmentsQ := uc.installment.Tx(tx)
	chargesQ := uc.installmentCharge.Tx(tx)
	err := uc.persistCheckoutDecisionWithAllocation(
		ctx,
		tx,
		decisionsQ,
		allocationsQ,
		installmentsQ,
		chargesQ,
		outboxQ,
		input,
		buyer.ID,
		buyer.CreditOwnerID,
		state.Merchant.ID,
		nil,
		fingerprint,
		state.Policy,
		evaluation.Financing,
		count,
		evaluation.Plan,
		state.Resolution.Evidence,
		facts,
		now,
		&output,
	)
	return output, err
}
