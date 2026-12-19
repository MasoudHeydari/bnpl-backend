package policymanagementuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CustomerFinancingFeeQuery carries trusted domain facts used to select the
// customer_financing_fee assignment for each installment order.
type CustomerFinancingFeeQuery struct {
	// CreditOwnerID selects credit_owner / credit_group scoped assignments.
	CreditOwnerID model.CreditOwnerID
	// MerchantProfileID selects merchant_profile scoped assignments.
	MerchantProfileID model.MerchantProfileID
	// FinancingPlanCode is the stable plan identity used in conditions.
	FinancingPlanCode string
	// InstallmentCount is the number of installment orders to resolve.
	InstallmentCount int
}

// InstallmentFeeEvaluation records one resolved installment fee rate so
// callers can persist traceable evidence on new purchases.
type InstallmentFeeEvaluation struct {
	// Order is the 1-based installment order.
	Order int
	// RateBPS is the applied rate in basis points (may be explicitly zero).
	RateBPS model.RateBPS
	// PolicyRef is the managed policy identity that produced the rate.
	PolicyRef policy.Ref
	// Evidence is the original managed selection for this installment order.
	Evidence EvidenceInput
}

// CustomerFinancingFees is an immutable per-order fee evaluator resolved
// inside the caller's transaction. Its BaseFee method is pure and safe to pass
// to checkout schedule generation.
type CustomerFinancingFees struct {
	policies    map[int]customerfinancingfee.Evaluator
	evaluations map[int]InstallmentFeeEvaluation
}

// BaseFee returns the fee for the given installment order and principal.
// Every order must have been resolved by CurrentCustomerFinancingFees.
func (f CustomerFinancingFees) BaseFee(order int, principalMinor uint64) (uint64, error) {
	const op = "policymanagementuc.CustomerFinancingFees.BaseFee"

	selected, ok := f.policies[order]
	if !ok {
		return 0, fmt.Errorf("%s: installment order %d was not resolved", op, order)
	}

	fee, err := selected.FeeForPrincipal(order, principalMinor)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}

	return fee, nil
}

// Evaluation returns the resolved evaluation for an installment order.
func (f CustomerFinancingFees) Evaluation(order int) (InstallmentFeeEvaluation, bool) {
	evaluation, ok := f.evaluations[order]

	return evaluation, ok
}

// CurrentCustomerFinancingFees resolves customer_financing_fee for installment
// orders 1..InstallmentCount at origination time for a new purchase.
//
// A missing assignment fails closed: zero customer fee is valid only when an
// effective policy explicitly configures a zero rate. Historical repayment and
// reconciliation never call this helper — they use fees already persisted on
// installment charges. Merchant commission is never consulted here.
func (r *Runtime) CurrentCustomerFinancingFees(
	ctx context.Context,
	tx repo.Tx,
	query CustomerFinancingFeeQuery,
) (CustomerFinancingFees, error) {
	const op = "policymanagementuc.Runtime.CurrentCustomerFinancingFees"

	if query.InstallmentCount < 1 {
		return CustomerFinancingFees{}, fmt.Errorf("%s: installment count must be positive", op)
	}

	scopes, err := r.OwnerScopes(ctx, tx, query.CreditOwnerID)
	if err != nil {
		return CustomerFinancingFees{}, fmt.Errorf("%s: owner scopes: %w", op, err)
	}

	if !query.MerchantProfileID.IsZero() {
		scopes = append(scopes, dynamicpolicy.Scope{Type: "merchant_profile", ID: query.MerchantProfileID.String()})
	}

	fees := CustomerFinancingFees{
		policies:    make(map[int]customerfinancingfee.Evaluator, query.InstallmentCount),
		evaluations: make(map[int]InstallmentFeeEvaluation, query.InstallmentCount),
	}

	for order := 1; order <= query.InstallmentCount; order++ {
		facts := customerfinancingfee.Facts(order, query.FinancingPlanCode, query.MerchantProfileID)

		candidate, evidence, resolveErr := r.selectForEvidence(
			ctx,
			tx,
			customerfinancingfee.FamilyCode,
			facts,
			scopes...,
		)
		if resolveErr != nil {
			if errors.Is(resolveErr, dynamicpolicy.ErrNotConfigured) {
				return CustomerFinancingFees{}, fmt.Errorf(
					"%s: resolve installment %d: %w",
					op,
					order,
					dynamicpolicy.ErrNotConfigured,
				)
			}

			return CustomerFinancingFees{}, fmt.Errorf("%s: resolve installment %d: %w", op, order, resolveErr)
		}

		ref := policy.Ref{ID: candidate.PolicyID, Version: candidate.Version}

		selected, newErr := dynamicpolicy.BuildCandidate[customerfinancingfee.Evaluator](r.registry, candidate, nil)
		if newErr != nil {
			return CustomerFinancingFees{}, fmt.Errorf("%s: bind installment %d policy: %w", op, order, newErr)
		}

		evaluation, evalErr := selected.Evaluate(order)
		if evalErr != nil {
			return CustomerFinancingFees{}, fmt.Errorf("%s: evaluate installment %d: %w", op, order, evalErr)
		}

		fees.policies[order] = selected
		evidence.Facts = map[string]any{
			"installment_order": order, "financing_plan_code": query.FinancingPlanCode, "rate_bps": evaluation.RateBPS,
		}
		fees.evaluations[order] = InstallmentFeeEvaluation{
			Order:     order,
			RateBPS:   evaluation.RateBPS,
			PolicyRef: ref,
			Evidence:  evidence,
		}
	}

	return fees, nil
}
