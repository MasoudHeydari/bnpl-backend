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
// one point with no merchant/global fallback. Callers must read the point from
// its authorized local scope and keep the policy revision fences in the same
// transaction as origination. This method alone never authorizes a purchase.
func (r *Runtime) CurrentPointFinancialTerms(
	ctx context.Context,
	tx repo.Tx,
	point model.MerchantAcceptancePoint,
	planCode string,
) (model.PointFinancialTerms, []EvidenceInput, error) {
	const op = "policymanagementuc.Runtime.CurrentPointFinancialTerms"
	if point.ID.IsZero() || point.MerchantProfileID.IsZero() || model.ValidateFinancingPlanCode(planCode) != nil {
		return model.PointFinancialTerms{}, nil, cerr.InvalidArgument(fmt.Errorf("%s: a scoped point and plan are required", op))
	}

	// This family is global, not a merchant declaration. Missing or
	// ambiguous applicable policy is a failure, never an unlimited ceiling.
	provisioningCandidate, provisioningEvidence, err := r.selectForEvidence(ctx, tx, merchantprovisioningv1.FamilyCode, nil)
	if err != nil {
		return model.PointFinancialTerms{}, nil, fmt.Errorf("%s: select point purchase ceilings: %w", op, err)
	}

	provisioning, err := dynamicpolicy.BuildCandidate[merchantprovisioning.Policy](r.registry, provisioningCandidate, nil)
	if err != nil {
		return model.PointFinancialTerms{}, nil, fmt.Errorf("%s: bind point purchase ceilings: %w", op, err)
	}

	limits := provisioning.PointLimits()
	if !limits.Valid() {
		return model.PointFinancialTerms{}, nil, cerr.ServiceUnavailable(dynamicpolicy.ErrNotConfigured)
	}

	const channel = model.PaymentLinkPurchaseChannel
	commissionFacts := merchantcommission.Facts(channel, planCode, point.MerchantProfileID)
	commissionCandidate, commissionEvidence, err := r.exactPointSelection(
		ctx,
		tx,
		point.ID,
		merchantcommission.FamilyCode,
		commissionFacts,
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
	settlementCandidate, settlementEvidence, err := r.exactPointSelection(
		ctx,
		tx,
		point.ID,
		merchantsettlement.FamilyCode,
		settlementFacts,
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

func (r *Runtime) exactPointSelection(
	ctx context.Context,
	tx repo.Tx,
	id model.MerchantAcceptancePointID,
	family string,
	facts map[string]condition.Value,
) (dynamicpolicy.Candidate, EvidenceInput, error) {
	candidate, evidence, err := r.selectForEvidence(
		ctx,
		tx,
		family,
		facts,
		dynamicpolicy.Scope{Type: dynamicpolicy.AcceptancePointScope, ID: id.String()},
	)
	if err != nil {
		return dynamicpolicy.Candidate{}, EvidenceInput{}, err
	}

	if !isExactPointCandidate(id, candidate) || candidate.PolicyID == "" || candidate.Version == "" {
		return dynamicpolicy.Candidate{}, EvidenceInput{}, cerr.ServiceUnavailable(dynamicpolicy.ErrNotConfigured)
	}

	return candidate, evidence, nil
}

func isExactPointCandidate(id model.MerchantAcceptancePointID, candidate dynamicpolicy.Candidate) bool {
	return !id.IsZero() && candidate.Scope == dynamicpolicy.AcceptancePointScope && candidate.SubjectID == id.String()
}
