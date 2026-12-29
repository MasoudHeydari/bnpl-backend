package policymanagementuc

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/businessrule"
	configured "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CurrentPointCheckoutWithPlan uses the existing owner/group checkout policy
// hierarchy. The only candidate is the exact plan already proved by the point's
// current Annex and point eligibility; there is no merchant-plan fallback.
func (r *Runtime) CurrentPointCheckoutWithPlan(
	ctx context.Context,
	tx repo.Tx,
	plans repo.FinancingPlanTxQueryer,
	owner model.CreditOwnerID,
	kind model.CreditKind,
	amount uint64,
	offer model.PointCheckoutOfferFreeze,
) (checkout.Policy, CheckoutFinancingPlanResolution, error) {
	if err := validatePointCheckoutPolicyInput(owner, kind, amount, offer); err != nil {
		return nil, CheckoutFinancingPlanResolution{}, err
	}

	evaluator, _, evidence, err := r.currentCheckoutWithEvidence(
		ctx,
		tx,
		kind,
		offer.Currency,
		amount,
		owner,
		offer.Source.MerchantProfileID,
	)
	if err != nil {
		return nil, CheckoutFinancingPlanResolution{}, err
	}

	if !slices.Contains(evaluator.Configuration().FinancingPlanCodes, offer.PlanCode) {
		return nil, CheckoutFinancingPlanResolution{}, ErrNoEligibleCheckoutFinancingPlan
	}

	plan, err := plans.LockByID(ctx, offer.PlanID)
	if err != nil {
		return nil, CheckoutFinancingPlanResolution{}, err
	}

	if !pointCheckoutPlanMatches(plan, kind, offer) {
		return nil, CheckoutFinancingPlanResolution{}, ErrNoEligibleCheckoutFinancingPlan
	}

	version, err := plans.GetVersion(ctx, plan.ID, offer.PlanVersionID)
	if err != nil {
		return nil, CheckoutFinancingPlanResolution{}, err
	}

	return bindPointCheckoutPolicy(evaluator, evidence, kind, offer, plan, version)
}

func validatePointCheckoutPolicyInput(owner model.CreditOwnerID, kind model.CreditKind, amount uint64, offer model.PointCheckoutOfferFreeze) error {
	const op = "policymanagementuc.Runtime.CurrentPointCheckoutWithPlan"

	if owner.IsZero() || !kind.IsValid() || amount == 0 || !offer.Currency.IsValid() ||
		offer.Source.MerchantProfileID.IsZero() || offer.Source.AcceptancePointID.IsZero() ||
		offer.PlanID.IsZero() || offer.PlanVersionID.IsZero() {
		return fmt.Errorf("%s: exact point policy input is required", op)
	}

	if !offer.AllowsPurchase(amount, kind) {
		return ErrNoEligibleCheckoutFinancingPlan
	}

	return nil
}

func pointCheckoutPlanMatches(plan model.FinancingPlan, kind model.CreditKind, offer model.PointCheckoutOfferFreeze) bool {
	return plan.ID == offer.PlanID && plan.Status == model.ActiveFinancingPlanStatus &&
		model.EffectiveCreditKind(plan.CreditKind) == kind && plan.Code == offer.PlanCode &&
		plan.CurrentVersion == offer.PlanVersion
}

func bindPointCheckoutPolicy(
	evaluator configured.Evaluator,
	evidence EvidenceInput,
	kind model.CreditKind,
	offer model.PointCheckoutOfferFreeze,
	plan model.FinancingPlan,
	version model.FinancingPlanVersion,
) (checkout.Policy, CheckoutFinancingPlanResolution, error) {
	if !slices.Contains(evaluator.Configuration().FinancingPlanCodes, offer.PlanCode) || !pointCheckoutPlanMatches(plan, kind, offer) {
		return nil, CheckoutFinancingPlanResolution{}, ErrNoEligibleCheckoutFinancingPlan
	}

	if !version.IsPublished() || version.ID != offer.PlanVersionID || version.PlanID != plan.ID ||
		version.Version != offer.PlanVersion || version.InstallmentCount != offer.InstallmentCount ||
		version.InitialPaymentRequired != offer.InitialPaymentRequired {
		return nil, CheckoutFinancingPlanResolution{}, ErrNoEligibleCheckoutFinancingPlan
	}

	err := version.ValidateExecutableCheckoutSchedule(plan.CreditKind)
	if err != nil {
		return nil, CheckoutFinancingPlanResolution{}, err
	}

	p, err := evaluator.Bind(version, businessrule.Active().FinancingMode)
	if err != nil {
		return nil, CheckoutFinancingPlanResolution{}, err
	}

	freeze := model.CheckoutFinancingPlanFreeze{
		CreditKind: kind, FinancingPlanID: plan.ID, FinancingPlanVersionID: version.ID,
		FinancingPlanCode: plan.Code, InitialPaymentRequired: version.InitialPaymentRequired,
	}
	err = freeze.Validate()
	if err != nil {
		return nil, CheckoutFinancingPlanResolution{}, err
	}

	evidence.Facts = maps.Clone(evidence.Facts)
	evidence.Facts["acceptance_point_id"] = offer.Source.AcceptancePointID.String()
	evidence.Facts["payment_link_version_id"] = offer.Source.PaymentLinkVersionID.String()

	return bindCheckoutPlanPresentation(p, plan.Code, version), CheckoutFinancingPlanResolution{
		Freeze: freeze, Version: version, Terms: p.Terms(), Evidence: evidence, evaluator: p,
	}, nil
}
