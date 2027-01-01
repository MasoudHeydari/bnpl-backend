package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// pointCommercialRead is an exact transaction-local read model. All mutable
// document and plan rows are locked before use; immutable receipts and latest
// control/eligibility events are loaded under the merchant fence.
type pointCommercialRead struct {
	profile       model.MerchantProfile
	point         model.MerchantAcceptancePoint
	heads         map[model.FinancingPlanID]model.Agreement
	agreements    map[model.AgreementID]model.Agreement
	consents      map[model.AgreementID]model.MerchantOnboardingConsent
	eligibilities map[model.PointEligibilityScope]model.PointEligibilityEvent
	controls      map[model.FinancingPlanID]model.PointPlanControlState
	plans         map[model.FinancingPlanID]model.FinancingPlan
	versions      map[model.FinancingPlanVersionID]model.FinancingPlanVersion
}

func (uc *UseCase) loadPointCommercialRead(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	profileID model.MerchantProfileID,
	pointID model.MerchantAcceptancePointID,
	selections []model.PointActivationPlanSelection,
) (pointCommercialRead, error) {
	const op = "agreementuc.UseCase.loadPointCommercialRead"
	out := pointCommercialRead{
		heads:         make(map[model.FinancingPlanID]model.Agreement),
		agreements:    make(map[model.AgreementID]model.Agreement),
		consents:      make(map[model.AgreementID]model.MerchantOnboardingConsent),
		eligibilities: make(map[model.PointEligibilityScope]model.PointEligibilityEvent),
		controls:      make(map[model.FinancingPlanID]model.PointPlanControlState),
		plans:         make(map[model.FinancingPlanID]model.FinancingPlan),
		versions:      make(map[model.FinancingPlanVersionID]model.FinancingPlanVersion),
	}
	if tx == nil || sources.Points == nil || sources.Plans == nil || sources.Policies == nil {
		return out, cerr.InternalError(fmt.Errorf("%s: exact point read dependencies are required", op))
	}
	ordered, err := model.CanonicalPointActivationPlans(selections)
	if err != nil {
		return out, cerr.InvalidArgument(err)
	}
	planIDs := make([]model.FinancingPlanID, 0, len(ordered))
	versionIDs := make([]model.FinancingPlanVersionID, 0, len(ordered))
	for _, selection := range ordered {
		planIDs = append(planIDs, selection.PlanID)
		versionIDs = append(versionIDs, selection.PlanVersionID)
	}

	profiles := uc.merchantProfiles.Tx(tx)
	out.profile, err = profiles.LockByID(ctx, profileID)
	if err != nil {
		return out, err
	}
	points := sources.Points.Tx(tx)
	out.point, err = points.GetByID(ctx, profileID, pointID)
	if err != nil {
		return out, err
	}

	q := uc.agreements.Tx(tx)
	heads, err := q.FindGoverningPointAnnexHeads(ctx, profileID, pointID, planIDs)
	if err != nil {
		return out, err
	}
	masterIDs := make([]model.AgreementID, 0, len(heads))
	annexIDs := make([]model.AgreementID, 0, len(heads))
	seenMaster := make(map[model.AgreementID]bool)
	for _, head := range heads {
		if head.AnnexPlanID == nil || head.AnnexPlanID.IsZero() {
			return out, cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
		}
		if _, duplicate := out.heads[*head.AnnexPlanID]; duplicate {
			return out, cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
		}
		out.heads[*head.AnnexPlanID] = head
		annexIDs = append(annexIDs, head.ID)
		if head.MasterAgreementID != nil && !head.MasterAgreementID.IsZero() && !seenMaster[*head.MasterAgreementID] {
			seenMaster[*head.MasterAgreementID] = true
			masterIDs = append(masterIDs, *head.MasterAgreementID)
		}
	}
	// Preserve the existing Master-before-Annex lock order.
	masters, err := q.LockByIDs(ctx, masterIDs)
	if err != nil {
		return out, err
	}
	annexes, err := q.LockByIDs(ctx, annexIDs)
	if err != nil {
		return out, err
	}
	for _, document := range append(masters, annexes...) {
		out.agreements[document.ID] = document
	}
	consents, err := q.GetMerchantOnboardingConsentsByIDs(ctx, append(masterIDs, annexIDs...))
	if err != nil {
		return out, err
	}
	for _, receipt := range consents {
		out.consents[receipt.Agreement.ID] = receipt
	}

	eligibilities, err := points.LatestEligibilities(ctx, profileID, pointID, ordered)
	if err != nil {
		return out, err
	}
	for _, eligibility := range eligibilities {
		out.eligibilities[eligibility.Scope] = eligibility
	}
	if out.point.Status == model.ActiveAcceptancePointStatus {
		controls, err := points.PlanControls(ctx, profileID, pointID, planIDs)
		if err != nil {
			return out, err
		}
		for _, control := range controls {
			out.controls[control.PlanID] = control.State
		}
	}
	plans := sources.Plans.Tx(tx)
	locked, err := plans.LockByIDs(ctx, planIDs)
	if err != nil {
		return out, err
	}
	for _, plan := range locked {
		out.plans[plan.ID] = plan
	}
	versions, err := plans.GetVersionsByIDs(ctx, versionIDs)
	if err != nil {
		return out, err
	}
	for _, version := range versions {
		out.versions[version.ID] = version
	}

	return out, nil
}

func (r pointCommercialRead) readers() pointCommercialEvidenceReaders {
	missing := cerr.ResourceNotFound(ErrPointCheckoutLegalEvidenceRequired)
	return pointCommercialEvidenceReaders{
		head: func(_ context.Context, scope model.Agreement) (model.Agreement, error) {
			if scope.MerchantProfileID == nil || *scope.MerchantProfileID != r.profile.ID ||
				scope.AcceptancePointID == nil || *scope.AcceptancePointID != r.point.ID || scope.AnnexPlanID == nil {
				return model.Agreement{}, missing
			}
			head, ok := r.heads[*scope.AnnexPlanID]
			if !ok {
				return model.Agreement{}, missing
			}
			return head, nil
		},
		agreement: r.readAgreement,
		point: func(_ context.Context, profile model.MerchantProfileID, point model.MerchantAcceptancePointID) (model.MerchantAcceptancePoint, error) {
			if profile != r.profile.ID || point != r.point.ID {
				return model.MerchantAcceptancePoint{}, missing
			}
			return r.point, nil
		},
		eligibility: func(_ context.Context, scope model.PointEligibilityScope) (model.PointEligibilityEvent, error) {
			event, ok := r.eligibilities[scope]
			if !ok {
				return model.PointEligibilityEvent{}, missing
			}
			return event, nil
		},
		control: func(_ context.Context, profile model.MerchantProfileID, point model.MerchantAcceptancePointID, plan model.FinancingPlanID) (model.PointPlanControlState, error) {
			if profile != r.profile.ID || point != r.point.ID {
				return model.PointPlanControlState{}, missing
			}
			return r.controls[plan], nil
		},
		plan: func(_ context.Context, id model.FinancingPlanID) (model.FinancingPlan, error) {
			plan, ok := r.plans[id]
			if !ok {
				return model.FinancingPlan{}, missing
			}
			return plan, nil
		},
		version: func(_ context.Context, planID model.FinancingPlanID, id model.FinancingPlanVersionID) (model.FinancingPlanVersion, error) {
			version, ok := r.versions[id]
			if !ok || version.PlanID != planID {
				return model.FinancingPlanVersion{}, missing
			}
			return version, nil
		},
	}
}

func (r pointCommercialRead) readAgreement(_ context.Context, id model.AgreementID) (model.Agreement, error) {
	document, ok := r.agreements[id]
	if !ok {
		return model.Agreement{}, cerr.ResourceNotFound(ErrPointCheckoutLegalEvidenceRequired)
	}
	return document, nil
}

func (r pointCommercialRead) readConsent(_ context.Context, id model.AgreementID) (model.MerchantOnboardingConsent, error) {
	receipt, ok := r.consents[id]
	if !ok {
		return model.MerchantOnboardingConsent{}, cerr.ResourceNotFound(ErrPointCheckoutLegalEvidenceRequired)
	}
	return receipt, nil
}
