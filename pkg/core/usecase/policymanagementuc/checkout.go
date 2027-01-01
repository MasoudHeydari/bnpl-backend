package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/businessrule"
	configured "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CurrentCheckout resolves the matching checkout assignment and returns the
// decoded schema-v2 configuration plus policy reference. Installment terms
// require ResolveCheckoutFinancingPlan / CurrentCheckoutWithPlan — configuration
// alone only carries ordered financing_plan_codes and shared windows/caps.
func (r *Runtime) CurrentCheckout(
	ctx context.Context,
	tx repo.Tx,
	kind model.CreditKind,
	currency model.Currency,
	amount uint64,
	owner model.CreditOwnerID,
	merchant model.MerchantProfileID,
) (configured.Configuration, policy.Ref, error) {
	evaluator, ref, _, err := r.currentCheckoutWithEvidence(
		ctx,
		tx,
		kind,
		currency,
		amount,
		owner,
		merchant,
	)
	if err != nil {
		return configured.Configuration{}, policy.Ref{}, err
	}

	return evaluator.Configuration(), ref, nil
}

func (r *Runtime) currentCheckoutWithEvidence(
	ctx context.Context,
	tx repo.Tx,
	kind model.CreditKind,
	currency model.Currency,
	amount uint64,
	owner model.CreditOwnerID,
	merchant model.MerchantProfileID,
) (configured.Evaluator, policy.Ref, EvidenceInput, error) {
	const op = "policymanagementuc.Runtime.CurrentCheckout"

	scopes, err := r.OwnerScopes(ctx, tx, owner)
	if err != nil {
		return nil, policy.Ref{}, EvidenceInput{}, err
	}

	if !merchant.IsZero() {
		scopes = append(scopes, dynamicpolicy.Scope{Type: "merchant_profile", ID: merchant.String()})
	}

	c, evidence, err := r.selectForEvidence(
		ctx,
		tx,
		configured.FamilyCode,
		configured.Facts(kind, currency, amount),
		scopes...,
	)
	if err != nil {
		return nil, policy.Ref{}, EvidenceInput{}, err
	}

	evaluator, err := dynamicpolicy.BuildCandidate[configured.Evaluator](r.registry, c, nil)
	if err != nil {
		return nil, policy.Ref{}, EvidenceInput{}, fmt.Errorf("%s: decode configuration: %w", op, err)
	}

	if model.EffectiveCreditKind(evaluator.Configuration().CreditKind) != model.EffectiveCreditKind(kind) {
		return nil, policy.Ref{}, EvidenceInput{}, cerr.ServiceUnavailable(
			fmt.Errorf("%s: checkout policy selected for wrong credit kind", op),
		)
	}

	evidence.Facts = map[string]any{"requested_amount_minor": amount, "credit_kind": kind, "currency": currency}
	return evaluator, policy.Ref{ID: c.PolicyID, Version: c.Version}, evidence, nil
}

// CurrentCheckoutWithPlan resolves the checkout assignment and the first
// eligible Financing Plan for the purchase. decisionuc should prefer this
// (or CurrentCheckout + ResolveCheckoutFinancingPlan) so Decision freezes the
// real plan id/version/code.
func (r *Runtime) CurrentCheckoutWithPlan(
	ctx context.Context,
	tx repo.Tx,
	kind model.CreditKind,
	currency model.Currency,
	amount uint64,
	owner model.CreditOwnerID,
	merchant model.MerchantProfileID,
	channel model.PurchaseChannel,
	deps CheckoutFinancingPlanRepos,
) (checkout.Policy, CheckoutFinancingPlanResolution, error) {
	const op = "policymanagementuc.Runtime.CurrentCheckoutWithPlan"

	evaluator, _, evidence, err := r.currentCheckoutWithEvidence(
		ctx,
		tx,
		kind,
		currency,
		amount,
		owner,
		merchant,
	)
	if err != nil {
		return nil, CheckoutFinancingPlanResolution{}, err
	}

	resolution, err := ResolveCheckoutFinancingPlan(ctx, deps, CheckoutFinancingPlanQuery{
		Configuration:               evaluator.Configuration(),
		MerchantProfileID:           merchant,
		Channel:                     channel,
		CreditKind:                  kind,
		AmountMinor:                 amount,
		Currency:                    currency,
		At:                          r.clock.Now(),
		RequireCooperationAgreement: true,
		verifyTerms: func(agreement model.Agreement, plan model.FinancingPlanVersion) error {
			return r.RequireMerchantAgreementTerms(
				ctx,
				tx,
				agreement,
				channel,
				currency,
				plan,
			)
		},
		bind: func(plan model.FinancingPlanVersion) (checkout.Policy, error) {
			return evaluator.Bind(plan, businessrule.Active().FinancingMode)
		},
	})
	if err != nil {
		return nil, CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: %w", op, err)
	}

	resolution.Evidence = evidence
	return bindCheckoutPlanPresentation(resolution.evaluator, resolution.Freeze.FinancingPlanCode, resolution.Version), resolution, nil
}

// HistoricalCheckout keeps historical references independent of active
// assignment selection. A managed UUID is always resolved by exact version
// through the Runtime and never falls back to a compiled default. A non-UUID
// reference is a compiled identity and is resolved only through the explicitly
// injected legacy registry; a nil registry is an error, not a silent default.
//
// Schema-v2 managed configurations no longer embed installment terms. Managed
// UUID historical resolution therefore cannot rebuild a checkout.Policy from
// financing_plan_codes alone — callers that need Terms must use the freeze on
// the decision allocation (or a compiled legacy registry identity).
func (r *Runtime) HistoricalCheckout(ctx context.Context, q repo.Queryer, legacy *checkout.Registry, ref policy.Ref) (checkout.Policy, error) {
	const op = "policymanagementuc.Runtime.HistoricalCheckout"

	if _, err := uuid.Parse(ref.ID); err != nil {
		return resolveLegacyCheckout(op, legacy, ref)
	}

	if _, err := buildHistoricalEvaluator[configured.Evaluator](
		ctx,
		r,
		q,
		configured.FamilyCode,
		ref,
		nil,
	); err != nil {
		return nil, err
	}

	return nil, fmt.Errorf(
		"%s: managed checkout policy %s requires a frozen financing plan to rebuild terms; use a compiled legacy registry identity or the allocation freeze",
		op,
		ref,
	)
}

// ReadCheckout is for callers outside any database connection or transaction.
// In transaction-scoped code use HistoricalCheckout with the existing scope.
func (r *Runtime) ReadCheckout(ctx context.Context, pool repo.Pool, legacy *checkout.Registry, ref policy.Ref) (p checkout.Policy, err error) {
	const op = "policymanagementuc.Runtime.ReadCheckout"

	if _, e := uuid.Parse(ref.ID); e != nil {
		return resolveLegacyCheckout(op, legacy, ref)
	}

	err = pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		p, err = r.HistoricalCheckout(ctx, c, legacy, ref)
		return err
	})

	return
}

func resolveLegacyCheckout(op string, legacy *checkout.Registry, ref policy.Ref) (checkout.Policy, error) {
	if legacy == nil {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: compiled checkout policy %q is not resolvable without an explicit legacy registry", op, ref.ID))
	}

	return legacy.Resolve(ref)
}
