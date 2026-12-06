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
) (merchantcommission.Policy, policy.Ref, error) {
	const op = "policymanagementuc.Runtime.CurrentMerchantCommission"

	facts := merchantcommission.Facts(query.PurchaseChannel, query.FinancingPlanCode, query.MerchantProfileID)

	candidate, err := r.Resolve(ctx, tx, merchantcommission.FamilyCode, facts, merchantProfileScopes(query.MerchantProfileID)...)
	if err != nil {
		return merchantcommission.Policy{}, policy.Ref{}, fmt.Errorf("%s: resolve: %w", op, err)
	}

	ref := policy.Ref{ID: candidate.PolicyID, Version: candidate.Version}

	selected, err := merchantcommission.NewConfigured(ref, candidate.Configuration)
	if err != nil {
		return merchantcommission.Policy{}, policy.Ref{}, fmt.Errorf("%s: bind policy: %w", op, err)
	}

	return selected, ref, nil
}

// CurrentMerchantSettlement resolves merchant_settlement for one merchant.
// A missing assignment fails closed.
func (r *Runtime) CurrentMerchantSettlement(
	ctx context.Context,
	tx repo.Tx,
	query MerchantSettlementQuery,
) (merchantsettlement.Policy, policy.Ref, error) {
	const op = "policymanagementuc.Runtime.CurrentMerchantSettlement"

	facts := merchantsettlement.Facts(query.MerchantProfileID, query.FinancingPlanCode)

	candidate, err := r.Resolve(ctx, tx, merchantsettlement.FamilyCode, facts, merchantProfileScopes(query.MerchantProfileID)...)
	if err != nil {
		return merchantsettlement.Policy{}, policy.Ref{}, fmt.Errorf("%s: resolve: %w", op, err)
	}

	ref := policy.Ref{ID: candidate.PolicyID, Version: candidate.Version}

	selected, err := merchantsettlement.NewConfigured(ref, candidate.Configuration)
	if err != nil {
		return merchantsettlement.Policy{}, policy.Ref{}, fmt.Errorf("%s: bind policy: %w", op, err)
	}

	return selected, ref, nil
}

// HistoricalMerchantSettlement loads the exact published merchant_settlement
// version identified by ref. It never consults current assignments, so a
// pinned activation quote stays processable after the current policy changes
// or is withdrawn.
func (r *Runtime) HistoricalMerchantSettlement(
	ctx context.Context,
	q repo.Queryer,
	ref policy.Ref,
) (merchantsettlement.Policy, error) {
	const op = "policymanagementuc.Runtime.HistoricalMerchantSettlement"

	version, err := r.Historical(ctx, q, merchantsettlement.FamilyCode, ref)
	if err != nil {
		return merchantsettlement.Policy{}, fmt.Errorf("%s: load version: %w", op, err)
	}

	selected, err := merchantsettlement.NewConfigured(ref, version.Configuration)
	if err != nil {
		return merchantsettlement.Policy{}, fmt.Errorf("%s: bind policy: %w", op, err)
	}

	return selected, nil
}

func merchantProfileScopes(merchantProfileID model.MerchantProfileID) []dynamicpolicy.Scope {
	if merchantProfileID.IsZero() {
		return nil
	}

	return []dynamicpolicy.Scope{{Type: "merchant_profile", ID: merchantProfileID.String()}}
}
