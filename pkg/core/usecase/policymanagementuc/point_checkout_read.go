package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	configured "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PointCheckoutPolicyReadInput carries a plan and exact version already
// locked by the shared legal reader. It is used only to show current options.
type PointCheckoutPolicyReadInput struct {
	Kind    model.CreditKind
	Offer   model.PointCheckoutOfferFreeze
	Plan    model.FinancingPlan
	Version model.FinancingPlanVersion
}

type PointCheckoutPolicyReadResult struct {
	Policy     checkout.Policy
	Resolution CheckoutFinancingPlanResolution
	Err        error
}

// ReadPointCheckoutPolicies evaluates each credit kind once at the exact
// owner/amount/currency context, then binds and validates every plan separately.
// Commitment still calls CurrentPointCheckoutWithPlan to acquire fresh evidence.
func (r *Runtime) ReadPointCheckoutPolicies(
	ctx context.Context,
	tx repo.Tx,
	owner model.CreditOwnerID,
	amount uint64,
	merchant model.MerchantProfileID,
	currency model.Currency,
	inputs []PointCheckoutPolicyReadInput,
) []PointCheckoutPolicyReadResult {
	const op = "policymanagementuc.Runtime.ReadPointCheckoutPolicies"
	type kindEvidence struct {
		evaluator configured.Evaluator
		evidence  EvidenceInput
		err       error
	}
	byKind := make(map[model.CreditKind]kindEvidence)
	out := make([]PointCheckoutPolicyReadResult, len(inputs))
	for i, item := range inputs {
		if item.Offer.Source.MerchantProfileID != merchant || item.Offer.Currency != currency {
			out[i].Err = fmt.Errorf("%s: checkout scope differs", op)
			continue
		}
		if err := validatePointCheckoutPolicyInput(owner, item.Kind, amount, item.Offer); err != nil {
			out[i].Err = err
			continue
		}

		observed, ok := byKind[item.Kind]
		if !ok {
			observed.evaluator, _, observed.evidence, observed.err = r.currentCheckoutWithEvidence(ctx, tx, item.Kind, currency, amount, owner, merchant)
			byKind[item.Kind] = observed
		}
		if observed.err != nil {
			out[i].Err = observed.err
			continue
		}

		out[i].Policy, out[i].Resolution, out[i].Err = bindPointCheckoutPolicy(observed.evaluator, observed.evidence, item.Kind, item.Offer, item.Plan, item.Version)
	}
	return out
}
