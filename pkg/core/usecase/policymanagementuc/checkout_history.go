package policymanagementuc

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/businessrule"
	configured "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type checkoutHistory struct {
	allocations repo.CheckoutDecisionAllocation
	plans       repo.FinancingPlan
}

// WithCheckoutHistory wires repositories before Runtime is shared by the
// application. Managed replays fail closed if the immutable inputs are absent.
func (r *Runtime) WithCheckoutHistory(allocations repo.CheckoutDecisionAllocation, plans repo.FinancingPlan) error {
	const op = "policymanagementuc.Runtime.WithCheckoutHistory"

	if allocations == nil || plans == nil {
		return fmt.Errorf("%s: checkout history requires allocation and financing plan repositories", op)
	}

	r.checkoutHistory = checkoutHistory{allocations: allocations, plans: plans}
	return nil
}

// HistoricalCheckoutForDecision reconstructs an exact managed checkout with its
// persisted financing-plan version, not today's plan, rules, or assignments.
// This includes payment/repayment operations on already-created obligations.
func (r *Runtime) HistoricalCheckoutForDecision(ctx context.Context, scope repo.Queryer, legacy *checkout.Registry, decision model.Decision) (checkout.Policy, error) {
	const op = "policymanagementuc.Runtime.HistoricalCheckoutForDecision"
	ref := policy.Ref{ID: decision.PolicyID, Version: decision.PolicyVersion}
	if _, err := uuid.Parse(ref.ID); err != nil {
		return resolveLegacyCheckout(op, legacy, ref)
	}

	history := r.checkoutHistory
	if history.allocations == nil || history.plans == nil {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: checkout history is not wired", op))
	}

	var allocations repo.CheckoutDecisionAllocationQueryer
	var plans repo.FinancingPlanQueryer
	switch q := scope.(type) {
	case repo.Tx:
		allocations, plans = history.allocations.Tx(q), history.plans.Tx(q)

	case repo.Conn:
		allocations, plans = history.allocations.Conn(q), history.plans.Conn(q)

	default:
		return nil, fmt.Errorf("%s: existing connection or transaction required", op)
	}

	evaluator, err := buildHistoricalEvaluator[configured.Evaluator](
		ctx,
		r,
		scope,
		configured.FamilyCode,
		ref,
		nil,
	)
	if err != nil {
		return nil, err
	}

	allocation, err := allocations.GetByDecisionID(ctx, decision.ID)
	if err != nil {
		return nil, fmt.Errorf("%s: read frozen checkout allocation: %w", op, err)
	}

	freeze := allocation.FinancingPlanFreeze()
	if err := freeze.Validate(); err != nil {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: validate financing plan freeze: %w", op, err))
	}

	cfg := evaluator.Configuration()
	if allocation.DecisionID != decision.ID || cfg.CreditKind != freeze.CreditKind || !slices.Contains(cfg.FinancingPlanCodes, freeze.FinancingPlanCode) {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: frozen checkout allocation does not match the decision and policy", op))
	}

	version, err := plans.GetVersion(ctx, freeze.FinancingPlanID, freeze.FinancingPlanVersionID)
	if err != nil {
		return nil, fmt.Errorf("%s: read frozen financing plan version: %w", op, err)
	}

	if !version.IsPublished() || version.PlanID != freeze.FinancingPlanID || version.ID != freeze.FinancingPlanVersionID ||
		version.InitialPaymentRequired != freeze.InitialPaymentRequired || version.InstallmentCount != allocation.InstallmentCount {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: financing plan version does not match the persisted freeze", op))
	}

	rule, err := businessrule.Resolve(allocation.BusinessRuleID, allocation.BusinessRuleVersion)
	if err != nil {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: resolve frozen business rule: %w", op, err))
	}

	return evaluator.Bind(version, rule.FinancingMode)
}

// ReadCheckoutForDecision is the connection-owning form for callers outside a
// transaction. Legacy compiled identity never acquires an extra connection.
func (r *Runtime) ReadCheckoutForDecision(ctx context.Context, pool repo.Pool, legacy *checkout.Registry, decision model.Decision) (p checkout.Policy, err error) {
	ref := policy.Ref{ID: decision.PolicyID, Version: decision.PolicyVersion}
	if _, parseErr := uuid.Parse(ref.ID); parseErr != nil {
		return resolveLegacyCheckout("policymanagementuc.Runtime.ReadCheckoutForDecision", legacy, ref)
	}

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		p, err = r.HistoricalCheckoutForDecision(ctx, conn, legacy, decision)
		return err
	})
	return
}
