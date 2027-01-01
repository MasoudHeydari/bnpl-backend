package agreementuc

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ReadOnboardingAnnexReusability evaluates each current plan under one short
// local transaction. A missing governed policy affects only that version;
// malformed policy and infrastructure errors remain distinguishable failures.
func (a *MerchantAccess) ReadOnboardingAnnexReusability(ctx context.Context, sources PointAnnexDraftSources, inputs []EnsureOnboardingAnnexInput) (map[model.AgreementID]bool, map[model.FinancingPlanVersionID]bool, error) {
	if len(inputs) > 0 {
		if err := authorizeMerchantWorkspace(ctx, inputs[0].MerchantID, permission.MerchantParticipationsReadMerchant); err != nil {
			return nil, nil, err
		}
	}

	return a.readOnboardingAnnexReusability(ctx, sources, inputs, nil)
}

// ReadContinuationAnnexReusability provides the same policy observation to a
// worker under a current claim and the exact application's Merchant lock.
func (a *MerchantAccess) ReadContinuationAnnexReusability(
	ctx context.Context, sources PointAnnexDraftSources, inputs []EnsureOnboardingAnnexInput, fence repo.OnboardingApplicationFence,
) (map[model.AgreementID]bool, map[model.FinancingPlanVersionID]bool, error) {
	if fence == nil {
		return nil, nil, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	return a.readOnboardingAnnexReusability(ctx, sources, inputs, fence)
}

func (a *MerchantAccess) readOnboardingAnnexReusability(
	ctx context.Context, sources PointAnnexDraftSources, inputs []EnsureOnboardingAnnexInput, fence repo.OnboardingApplicationFence,
) (map[model.AgreementID]bool, map[model.FinancingPlanVersionID]bool, error) {
	documents := map[model.AgreementID]bool{}
	available := map[model.FinancingPlanVersionID]bool{}
	if len(inputs) == 0 {
		return documents, available, nil
	}
	if sources.Points == nil || sources.Plans == nil || sources.Policies == nil {
		return nil, nil, cerr.ServiceUnavailable(model.ErrPointTermsNotCovered)
	}
	inputs = slices.Clone(inputs)
	slices.SortFunc(inputs, func(a, b EnsureOnboardingAnnexInput) int {
		return strings.Compare(a.Scope.PlanID.String(), b.Scope.PlanID.String())
	})
	first := inputs[0]
	err := a.uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		q := a.uc.agreements.Tx(tx)
		for _, in := range inputs {
			if in.MerchantID != first.MerchantID || in.Scope.MerchantProfileID != first.Scope.MerchantProfileID || in.Scope.AcceptancePointID != first.Scope.AcceptancePointID {
				return cerr.InvalidArgument(model.ErrPointTermsNotCovered)
			}
		}
		// Take the Merchant fence before projecting its documents.
		profilesQ := a.uc.merchantProfiles.Tx(tx)
		profile, err := profilesQ.LockByMerchantID(ctx, first.MerchantID)
		if err != nil {
			return err
		}
		if profile.ID != first.Scope.MerchantProfileID || profile.ExternalMerchantID != first.MerchantID {
			return cerr.ResourceNotFound(model.ErrPointTermsNotCovered)
		}
		if fence != nil {
			if err := fence(ctx, tx); err != nil {
				return err
			}
		}

		all, err := q.List(ctx, repo.AgreementListFilter{AgreementType: model.AcceptancePointCommercialAnnexAgreementType, MerchantProfileID: &profile.ID})
		if err != nil {
			return err
		}
		pointQ := sources.Points.Tx(tx)
		point, err := pointQ.GetByID(ctx, profile.ID, first.Scope.AcceptancePointID)
		if err != nil {
			return err
		}
		selected := make([]model.PointActivationPlanSelection, 0, len(inputs))
		for _, in := range inputs {
			selected = append(selected, model.PointActivationPlanSelection{PlanID: in.Scope.PlanID, PlanVersionID: in.Scope.PlanVersionID})
		}
		// A Wizard read has no mutation fence callback. Its common Merchant,
		// Master and Point remain locked for this transaction. All plans share
		// compiled candidates but still evaluate current policy and exact facts.
		// An arbitrary caller-supplied fence retains the original command path.
		shared := true
		for _, in := range inputs {
			if in.Fence != nil {
				shared = false
				break
			}
		}
		var read pointCommercialRead
		if shared {
			read, err = a.uc.loadPointCommercialRead(ctx, tx, sources, profile.ID, point.ID, selected)
			if err != nil {
				return err
			}
			sources.Policies = sources.Policies.ForPointRead(tx)
		}
		usable, err := FilterPointActivationPlans(ctx, tx, sources, point, selected)
		if err != nil {
			return err
		}
		var master model.Agreement
		if shared && len(usable) > 0 {
			if err := a.uc.RequireGoverningOnboardingMaster(ctx, tx, profile.ID); err != nil {
				return err
			}
			master, err = q.FindGoverningHead(ctx, model.Agreement{AgreementType: model.MerchantMasterAgreementType, MerchantProfileID: &profile.ID})
			if err != nil {
				return err
			}
		}

		// Parse each historical Annex evidence once. Matching still uses the exact
		// merchant/Point/plan/revision/Master scope, never merely plan identity.
		byVersion := make(map[model.FinancingPlanVersionID][]model.Agreement)
		for _, agreement := range all {
			if agreement.AcceptancePointID == nil || *agreement.AcceptancePointID != point.ID || agreement.SupersededAt != nil {
				continue
			}
			evidence, err := annexReservationEvidence(agreement)
			if err != nil {
				continue
			}
			byVersion[evidence.Scope.PlanVersionID] = append(byVersion[evidence.Scope.PlanVersionID], agreement)
		}

		for _, in := range inputs {
			selection := model.PointActivationPlanSelection{PlanID: in.Scope.PlanID, PlanVersionID: in.Scope.PlanVersionID}
			if !slices.Contains(usable, selection) {
				available[in.Scope.PlanVersionID] = false
				continue
			}
			var generation onboardingAnnexGeneration
			var err error
			if shared {
				if master.ID != in.MasterID || !master.IsEffectiveAt(a.uc.clock.Now().UTC()) {
					return cerr.Conflict(model.ErrPointTermsNotCovered)
				}

				generation, err = a.readOnboardingAnnexGeneration(
					ctx,
					tx,
					sources,
					in,
					profile.ID,
					point,
					master,
					read.readers(),
				)
			} else {
				generation, err = a.lockOnboardingAnnexGeneration(ctx, tx, sources, in, profile.ID)
			}
			if errors.Is(err, dynamicpolicy.ErrNotConfigured) {
				available[in.Scope.PlanVersionID] = false
				continue
			}
			if err != nil {
				return err
			}
			available[in.Scope.PlanVersionID] = true
			for _, agreement := range byVersion[in.Scope.PlanVersionID] {
				evidence, err := annexReservationEvidence(agreement)
				if err != nil || evidence.Scope != in.Scope || evidence.MasterID != in.MasterID || evidence.ApprovalRevision != in.ApprovalRevision {
					continue
				}
				documents[agreement.ID] = reusableOnboardingAnnex(agreement, generation, a.uc.clock.Now().UTC())
			}
		}
		return nil
	})
	return documents, available, err
}
