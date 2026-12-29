package decisionuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// PointCheckoutOptionAssessment evaluates one exact plan without a Decision.
type PointCheckoutOptionAssessment struct {
	Plan             model.PointActivationPlanSelection
	Evaluation       PointEvaluation
	TermsUnavailable bool
}

// EvaluatePointCheckoutOptions shares one buyer verification, transaction and
// credit-owner fence across the independently governed plan assessments.
func (uc *UseCase) EvaluatePointCheckoutOptions(ctx context.Context, sources PointEvaluationSources, inputs []PointEvaluationInput) ([]PointCheckoutOptionAssessment, error) {
	const op = "decisionuc.UseCase.EvaluatePointCheckoutOptions"
	if len(inputs) == 0 {
		return []PointCheckoutOptionAssessment{}, nil
	}
	if sources.Annex.Policies == nil {
		return nil, cerr.InternalError(fmt.Errorf("%s: point policy reader is required", op))
	}
	first := inputs[0]
	for _, input := range inputs {
		if err := validatePointEvaluationInput(op, sources, input); err != nil {
			return nil, err
		}
		if input.Source != first.Source || input.Subject != first.Subject || !input.Selection.IsValid() {
			return nil, model.ErrPointTermsNotCovered
		}
	}
	out := make([]PointCheckoutOptionAssessment, 0, len(inputs))
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			buyer, err := uc.lockVerifiedPointBuyer(ctx, tx, first)
			if err != nil {
				return err
			}
			q := sources.Checkout.Tx(tx)
			pointQ, ok := q.(repo.CheckoutSessionPointTxQueryer)
			if !ok {
				return fmt.Errorf("%s: point offer storage unavailable", op)
			}
			scoped := sources
			scoped.Annex.Policies = sources.Annex.Policies.ForPointRead(tx)
			common := &pointOptionFacts{}
			for _, input := range inputs {
				state := pointDecisionEvaluationState{optionFacts: common}
				evaluation, err := uc.evaluateLockedPointCheckout(ctx, tx, scoped, input, buyer, pointQ, &state)
				if err != nil {
					if errors.Is(err, model.ErrPointTermsNotCovered) || errors.Is(err, agreementuc.ErrPointCheckoutLegalEvidenceRequired) || errors.Is(err, dynamicpolicy.ErrNotConfigured) || errors.Is(err, policymanagementuc.ErrNoEligibleCheckoutFinancingPlan) {
						out = append(out, PointCheckoutOptionAssessment{Plan: input.Selection, TermsUnavailable: true})
						continue
					}
					return err
				}
				out = append(out, PointCheckoutOptionAssessment{Plan: input.Selection, Evaluation: evaluation})
			}
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return out, nil
}
