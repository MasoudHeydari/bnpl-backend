package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning"
	merchantprovisioningv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CurrentPointFinancialTerms evaluates the existing managed-policy families for
// one Point and plan in Point > Merchant > Channel Type > Global precedence. Callers must read the point from
// its authorized local scope and keep the policy revision fences in the same
// transaction as origination. This method alone never authorizes a purchase.
func (r *Runtime) CurrentPointFinancialTerms(
	ctx context.Context,
	tx repo.Tx,
	point model.MerchantAcceptancePoint,
	planCode string,
) (model.PointFinancialTerms, []EvidenceInput, error) {
	return r.currentPointFinancialTerms(ctx, tx, point, planCode, r.selectForEvidence)
}

type pointEvidenceSelector func(context.Context, repo.Tx, string, map[string]condition.Value, ...dynamicpolicy.Scope) (dynamicpolicy.Candidate, EvidenceInput, error)

func (r *Runtime) currentPointFinancialTerms(
	ctx context.Context,
	tx repo.Tx,
	point model.MerchantAcceptancePoint,
	planCode string,
	selectEvidence pointEvidenceSelector,
) (model.PointFinancialTerms, []EvidenceInput, error) {
	const op = "policymanagementuc.Runtime.CurrentPointFinancialTerms"
	if point.ID.IsZero() || point.MerchantProfileID.IsZero() || !point.SalesChannel.Kind.IsOnline() || model.ValidateFinancingPlanCode(planCode) != nil {
		return model.PointFinancialTerms{}, nil, cerr.InvalidArgument(fmt.Errorf("%s: a scoped point and plan are required", op))
	}

	// This family is global, not a merchant declaration. Missing or
	// ambiguous applicable policy is a failure, never an unlimited ceiling.
	provisioningCandidate, provisioningEvidence, err := selectEvidence(ctx, tx, merchantprovisioningv1.FamilyCode, nil)
	if err != nil {
		return model.PointFinancialTerms{}, nil, fmt.Errorf("%s: select point purchase ceilings: %w", op, err)
	}

	provisioning, err := dynamicpolicy.BuildCandidate[merchantprovisioning.Policy](r.registry, provisioningCandidate, nil)
	if err != nil {
		return model.PointFinancialTerms{}, nil, fmt.Errorf("%s: bind point purchase ceilings: %w", op, err)
	}

	limits := provisioning.PointLimits()
	if !limits.Valid() {
		return model.PointFinancialTerms{}, nil, cerr.ServiceUnavailable(fmt.Errorf("%s: invalid governed point purchase limits", op))
	}

	const channel = model.PaymentLinkPurchaseChannel
	commissionFacts := merchantcommission.Facts(channel, planCode, point.MerchantProfileID)
	commissionCandidate, commissionEvidence, err := r.pointCommercialSelection(
		ctx,
		tx,
		point,
		planCode,
		merchantcommission.FamilyCode,
		commissionFacts,
		selectEvidence,
	)
	if err != nil {
		return model.PointFinancialTerms{}, nil, fmt.Errorf("%s: select commission: %w", op, err)
	}

	commission, err := dynamicpolicy.BuildCandidate[merchantcommission.Evaluator](r.registry, commissionCandidate, nil)
	if err != nil {
		return model.PointFinancialTerms{}, nil, fmt.Errorf("%s: bind commission: %w", op, err)
	}

	rate, err := commission.Evaluate(channel)
	if err != nil {
		return model.PointFinancialTerms{}, nil, fmt.Errorf("%s: evaluate commission: %w", op, err)
	}

	settlementFacts := merchantsettlement.Facts(point.MerchantProfileID, planCode)
	settlementFacts["purchase_channel"] = condition.StringValue(string(channel))
	settlementCandidate, settlementEvidence, err := r.pointCommercialSelection(
		ctx,
		tx,
		point,
		planCode,
		merchantsettlement.FamilyCode,
		settlementFacts,
		selectEvidence,
	)
	if err != nil {
		return model.PointFinancialTerms{}, nil, fmt.Errorf("%s: select settlement: %w", op, err)
	}

	settlement, err := dynamicpolicy.BuildCandidate[merchantsettlement.Evaluator](r.registry, settlementCandidate, nil)
	if err != nil {
		return model.PointFinancialTerms{}, nil, fmt.Errorf("%s: bind settlement: %w", op, err)
	}

	schedule, err := settlement.Evaluate(settlementEvidence.Selection.EvaluatedAt)
	if err != nil {
		return model.PointFinancialTerms{}, nil, fmt.Errorf("%s: evaluate settlement: %w", op, err)
	}

	return model.PointFinancialTerms{
		AcceptancePointID:     point.ID,
		PurchaseLimits:        limits,
		Currency:              rate.Currency,
		CommissionBPS:         rate.RateBPS,
		CommissionUsedDefault: rate.UsedDefault,
		CommissionPolicy:      model.AgreementPolicyRef{ID: commissionCandidate.PolicyID, Version: commissionCandidate.Version},
		SettlementPolicy:      model.AgreementPolicyRef{ID: settlementCandidate.PolicyID, Version: settlementCandidate.Version},
		SettlementSchedule:    SettlementAgreementTerms(schedule),
	}, []EvidenceInput{provisioningEvidence, commissionEvidence, settlementEvidence}, nil
}

func (r *Runtime) pointCommercialSelection(
	ctx context.Context,
	tx repo.Tx,
	point model.MerchantAcceptancePoint,
	planCode string,
	family string,
	facts map[string]condition.Value,
	selectEvidence pointEvidenceSelector,
) (dynamicpolicy.Candidate, EvidenceInput, error) {
	const op = "policymanagementuc.Runtime.pointCommercialSelection"
	scopes := []dynamicpolicy.Scope{
		{Type: dynamicpolicy.AcceptancePointScope, ID: point.ID.String()},
		{Type: "merchant_profile", ID: point.MerchantProfileID.String()},
		{Type: dynamicpolicy.SalesChannelTypeScope, ID: string(point.SalesChannel.Kind)},
	}
	candidate, evidence, err := selectEvidence(
		ctx,
		tx,
		family,
		facts,
		scopes...,
	)
	if err != nil {
		return dynamicpolicy.Candidate{}, EvidenceInput{}, err
	}

	if !pointCommercialCandidateMatches(point, candidate) || candidate.PolicyID == "" || candidate.Version == "" {
		return dynamicpolicy.Candidate{}, EvidenceInput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: selected policy provenance does not match the point", op))
	}

	// Keep the precise trusted facts used for the plan and scope resolution,
	// even if a governed default applies to more than one Point.
	evidence.Facts = map[string]any{
		"acceptance_point_id": point.ID.String(),
		"merchant_profile_id": point.MerchantProfileID.String(),
		"sales_channel_type":  string(point.SalesChannel.Kind),
		"financing_plan_code": planCode,
		"purchase_channel":    string(model.PaymentLinkPurchaseChannel),
	}

	return candidate, evidence, nil
}

func pointCommercialCandidateMatches(point model.MerchantAcceptancePoint, candidate dynamicpolicy.Candidate) bool {
	switch candidate.Scope {
	case dynamicpolicy.AcceptancePointScope:
		return !point.ID.IsZero() && candidate.SubjectID == point.ID.String()

	case "merchant_profile":
		return !point.MerchantProfileID.IsZero() && candidate.SubjectID == point.MerchantProfileID.String()

	case dynamicpolicy.SalesChannelTypeScope:
		return point.SalesChannel.Kind.IsOnline() && candidate.SubjectID == string(point.SalesChannel.Kind)

	case "global":
		return candidate.SubjectID == "*"

	default:
		return false
	}
}
