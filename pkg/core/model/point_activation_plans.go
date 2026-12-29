package model

import (
	"slices"
	"strings"

	"github.com/google/uuid"
)

// PointActivationPlanSelection identifies one exact current plan revision
// selected in the trusted onboarding draft.
type PointActivationPlanSelection struct {
	PlanID        FinancingPlanID        `json:"plan_id"`
	PlanVersionID FinancingPlanVersionID `json:"plan_version_id"`
}

func (s PointActivationPlanSelection) IsValid() bool {
	return !s.PlanID.IsZero() && !s.PlanVersionID.IsZero()
}

// CanonicalPointActivationPlans rejects duplicate stable plans even if their
// requested versions differ. The canonical order also fences lock order.
func CanonicalPointActivationPlans(in []PointActivationPlanSelection) ([]PointActivationPlanSelection, error) {
	out := slices.Clone(in)
	if len(out) == 0 {
		return nil, ErrInvalidAcceptancePointTransition
	}

	slices.SortFunc(out, func(a, b PointActivationPlanSelection) int {
		return strings.Compare(a.PlanID.String(), b.PlanID.String())
	})
	for i, plan := range out {
		if !plan.IsValid() || (i > 0 && plan.PlanID == out[i-1].PlanID) {
			return nil, ErrInvalidAcceptancePointTransition
		}
	}

	return out, nil
}

// PointActivationPlanEvidence freezes one separately accepted Annex, its
// approved revision and the policies evaluated for this exact plan.
type PointActivationPlanEvidence struct {
	PointActivationPlanSelection
	Annex                  PointOfferAgreementFreeze `json:"annex"`
	AnnexConsentCommandID  uuid.UUID                 `json:"annex_consent_command_id"`
	ApprovalRevision       int64                     `json:"approval_revision"`
	AcceptedPurchaseLimits PointPurchaseLimits       `json:"accepted_purchase_limits"`
	CurrentPurchaseLimits  PointPurchaseLimits       `json:"current_purchase_limits"`
	CommissionPolicy       AgreementPolicyRef        `json:"commission_policy"`
	SettlementPolicy       AgreementPolicyRef        `json:"settlement_policy"`
}

func (p PointActivationPlanEvidence) valid(master PointOfferAgreementFreeze, masterConsent uuid.UUID) bool {
	return p.PointActivationPlanSelection.IsValid() && p.Annex.valid() && p.Annex.ID != master.ID &&
		p.AnnexConsentCommandID != uuid.Nil && p.AnnexConsentCommandID != masterConsent && p.ApprovalRevision > 0 &&
		p.AcceptedPurchaseLimits.Valid() && p.CurrentPurchaseLimits.Valid() &&
		p.CommissionPolicy.ID != "" && p.CommissionPolicy.Version != "" &&
		p.SettlementPolicy.ID != "" && p.SettlementPolicy.Version != ""
}

// ExactPlan retrieves a proof only by both typed identities, never by order or
// by a plan version detached from its stable plan.
func (e PointActivationEvidence) ExactPlan(selection PointActivationPlanSelection) (PointActivationPlanEvidence, bool) {
	for _, plan := range e.Plans {
		if plan.PointActivationPlanSelection == selection && plan.valid(e.Master, e.MasterConsentCommandID) {
			return plan, true
		}
	}

	return PointActivationPlanEvidence{}, false
}
