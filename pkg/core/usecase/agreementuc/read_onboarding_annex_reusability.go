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
	if err := authorizeMerchantWorkspace(ctx, first.MerchantID, permission.MerchantParticipationsReadMerchant); err != nil {
		return nil, nil, err
	}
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
		usable, err := FilterPointActivationPlans(ctx, tx, sources, point, selected)
		if err != nil {
			return err
		}
		for _, in := range inputs {
			selection := model.PointActivationPlanSelection{PlanID: in.Scope.PlanID, PlanVersionID: in.Scope.PlanVersionID}
			if !slices.Contains(usable, selection) {
				available[in.Scope.PlanVersionID] = false
				continue
			}
			generation, err := a.lockOnboardingAnnexGeneration(ctx, tx, sources, in, profile.ID)
			if errors.Is(err, dynamicpolicy.ErrNotConfigured) {
				available[in.Scope.PlanVersionID] = false
				continue
			}
			if err != nil {
				return err
			}
			available[in.Scope.PlanVersionID] = true
			for _, agreement := range all {
				if agreement.AcceptancePointID == nil || *agreement.AcceptancePointID != in.Scope.AcceptancePointID || agreement.SupersededAt != nil {
					continue
				}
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
