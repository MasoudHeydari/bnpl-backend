package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// MerchantCommissionQuery carries trusted purchase facts used to select the
// merchant_commission assignment.
type MerchantCommissionQuery struct {
	// MerchantProfileID selects merchant_profile scoped assignments.
	MerchantProfileID model.MerchantProfileID
	// PurchaseChannel is the channel the purchase was made through.
	PurchaseChannel model.PurchaseChannel
	// FinancingPlanCode is the stable plan identity used in conditions.
	FinancingPlanCode string
}

// MerchantSettlementQuery carries trusted facts used to select the
// merchant_settlement assignment.
type MerchantSettlementQuery struct {
	// MerchantProfileID selects merchant_profile scoped assignments.
	MerchantProfileID model.MerchantProfileID
	// FinancingPlanCode is the stable plan identity used in conditions.
	FinancingPlanCode string
}

// CurrentMerchantCommission resolves merchant_commission for one purchase.
// A missing assignment fails closed; zero commission requires an explicit
// effective policy rate.
func (r *Runtime) CurrentMerchantCommission(
	ctx context.Context,
	tx repo.Tx,
	query MerchantCommissionQuery,
) (merchantcommission.Evaluator, policy.Ref, error) {
	selected, ref, _, err := r.CurrentMerchantCommissionWithEvidence(ctx, tx, query)

	return selected, ref, err
}

// CurrentMerchantCommissionWithEvidence returns the evaluator and the same
// selection's provenance, held under the policy-family revision fence.
func (r *Runtime) CurrentMerchantCommissionWithEvidence(
	ctx context.Context,
	tx repo.Tx,
	query MerchantCommissionQuery,
) (merchantcommission.Evaluator, policy.Ref, EvidenceInput, error) {
	const op = "policymanagementuc.Runtime.CurrentMerchantCommissionWithEvidence"

	facts := merchantcommission.Facts(query.PurchaseChannel, query.FinancingPlanCode, query.MerchantProfileID)

	candidate, evidence, err := r.selectForEvidence(
		ctx,
		tx,
		merchantcommission.FamilyCode,
		facts,
		merchantProfileScopes(query.MerchantProfileID)...,
	)
	if err != nil {
		return nil, policy.Ref{}, EvidenceInput{}, fmt.Errorf("%s: resolve: %w", op, err)
	}

	ref := policy.Ref{ID: candidate.PolicyID, Version: candidate.Version}

	selected, err := dynamicpolicy.BuildCandidate[merchantcommission.Evaluator](r.registry, candidate, nil)
	if err != nil {
		return nil, policy.Ref{}, EvidenceInput{}, fmt.Errorf("%s: bind policy: %w", op, err)
	}

	return selected, ref, evidence, nil
}

// CurrentMerchantSettlement resolves merchant_settlement for one merchant.
// A missing assignment fails closed.
func (r *Runtime) CurrentMerchantSettlement(
	ctx context.Context,
	tx repo.Tx,
	query MerchantSettlementQuery,
) (merchantsettlement.Evaluator, policy.Ref, error) {
	selected, ref, _, err := r.CurrentMerchantSettlementWithEvidence(ctx, tx, query)

	return selected, ref, err
}

// CurrentMerchantSettlementWithEvidence returns the evaluator and the same
// selection's provenance, held under the policy-family revision fence.
func (r *Runtime) CurrentMerchantSettlementWithEvidence(
	ctx context.Context,
	tx repo.Tx,
	query MerchantSettlementQuery,
) (merchantsettlement.Evaluator, policy.Ref, EvidenceInput, error) {
	const op = "policymanagementuc.Runtime.CurrentMerchantSettlementWithEvidence"

	facts := merchantsettlement.Facts(query.MerchantProfileID, query.FinancingPlanCode)

	candidate, evidence, err := r.selectForEvidence(
		ctx,
		tx,
		merchantsettlement.FamilyCode,
		facts,
		merchantProfileScopes(query.MerchantProfileID)...,
	)
	if err != nil {
		return nil, policy.Ref{}, EvidenceInput{}, fmt.Errorf("%s: resolve: %w", op, err)
	}

	ref := policy.Ref{ID: candidate.PolicyID, Version: candidate.Version}

	selected, err := dynamicpolicy.BuildCandidate[merchantsettlement.Evaluator](r.registry, candidate, nil)
	if err != nil {
		return nil, policy.Ref{}, EvidenceInput{}, fmt.Errorf("%s: bind policy: %w", op, err)
	}

	return selected, ref, evidence, nil
}

// HistoricalMerchantCommission loads the published merchant_commission version
// accepted at agreement issuance without consulting current assignments.
func (r *Runtime) HistoricalMerchantCommission(ctx context.Context, q repo.Queryer, ref policy.Ref) (merchantcommission.Evaluator, error) {
	return buildHistoricalEvaluator[merchantcommission.Evaluator](
		ctx,
		r,
		q,
		merchantcommission.FamilyCode,
		ref,
		nil,
	)
}

// HistoricalMerchantSettlement loads the exact published merchant_settlement
// version identified by ref. It never consults current assignments, so a
// pinned activation quote stays processable after the current policy changes
// or is withdrawn.
func (r *Runtime) HistoricalMerchantSettlement(
	ctx context.Context,
	q repo.Queryer,
	ref policy.Ref,
) (merchantsettlement.Evaluator, error) {
	return buildHistoricalEvaluator[merchantsettlement.Evaluator](
		ctx,
		r,
		q,
		merchantsettlement.FamilyCode,
		ref,
		nil,
	)
}

func merchantProfileScopes(merchantProfileID model.MerchantProfileID) []dynamicpolicy.Scope {
	if merchantProfileID.IsZero() {
		return nil
	}

	return []dynamicpolicy.Scope{{Type: "merchant_profile", ID: merchantProfileID.String()}}
}
