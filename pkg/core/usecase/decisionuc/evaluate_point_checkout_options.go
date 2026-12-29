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
	out := make([]PointCheckoutOptionAssessment, len(inputs))
	selections := make([]model.PointActivationPlanSelection, 0, len(inputs))
	for i, input := range inputs {
		out[i].Plan = input.Selection
		selections = append(selections, input.Selection)
	}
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

			evidence, err := sources.Agreements.LockPointCheckoutEvidenceForPlans(ctx, tx, pointQ, sources.Annex, first.Source, selections)
			if err != nil {
				if !pointOptionUnavailable(err) {
					return err
				}
				for i := range out {
					out[i].TermsUnavailable = true
				}
				return nil
			}
			if len(evidence) != len(inputs) {
				return cerr.InternalError(fmt.Errorf("%s: exact plan evidence is incomplete", op))
			}
			terms, err := pointQ.ReadLockedPointCheckoutTerms(ctx, first.Source)
			if err != nil {
				return err
			}
			policyInputs := make([]policymanagementuc.PointCheckoutPolicyReadInput, 0, len(inputs))
			indices := make([]int, 0, len(inputs))
			for i, result := range evidence {
				if result.Err != nil {
					if !pointOptionUnavailable(result.Err) {
						return result.Err
					}
					out[i].TermsUnavailable = true
					continue
				}
				if terms.Currency != result.Evidence.Offer.Currency {
					out[i].TermsUnavailable = true
					continue
				}
				policyInputs = append(policyInputs, policymanagementuc.PointCheckoutPolicyReadInput{
					Kind: inputs[i].Kind, Offer: result.Evidence.Offer,
					Plan: result.Evidence.Plan, Version: result.Evidence.Version,
				})
				indices = append(indices, i)
			}
			if len(indices) == 0 {
				return nil
			}

			// The source lock holds the Merchant and Checkout fences, while
			// verified buyer/owner locks remain held for the entire preview.
			pointsQ := sources.Annex.Points.Tx(tx)
			point, err := pointsQ.GetByID(ctx, first.Source.MerchantProfileID, first.Source.AcceptancePointID)
			if err != nil {
				return err
			}
			merchantQ := uc.merchantProfile.Tx(tx)
			merchant, err := merchantQ.GetByID(ctx, first.Source.MerchantProfileID)
			if err != nil {
				return err
			}
			if err := uc.jurisdictions.RequireOriginationEnabled(merchant.Jurisdiction); err != nil {
				return err
			}

			policies := uc.managedRuntime.ReadPointCheckoutPolicies(ctx, tx, buyer.CreditOwnerID, terms.AmountMinor, merchant.ID, terms.Currency, policyInputs)
			common := &pointOptionFacts{}
			for i, policy := range policies {
				index := indices[i]
				if policy.Err != nil {
					if !pointOptionUnavailable(policy.Err) {
						return policy.Err
					}
					out[index].TermsUnavailable = true
					continue
				}
				state := pointDecisionEvaluationState{optionFacts: common, Legal: evidence[index].Evidence}
				evaluation, err := uc.assessPointCredit(ctx, tx, inputs[index].Kind, terms, buyer, merchant, point, policy.Policy, policy.Resolution.Freeze, &state)
				if err != nil {
					if !pointOptionUnavailable(err) {
						return err
					}
					out[index].TermsUnavailable = true
					continue
				}
				out[index].Evaluation = evaluation
			}
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return out, nil
}

func pointOptionUnavailable(err error) bool {
	return errors.Is(err, model.ErrPointTermsNotCovered) ||
		errors.Is(err, agreementuc.ErrPointCheckoutLegalEvidenceRequired) ||
		errors.Is(err, dynamicpolicy.ErrNotConfigured) ||
		errors.Is(err, policymanagementuc.ErrNoEligibleCheckoutFinancingPlan)
}
