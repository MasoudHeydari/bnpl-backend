package agreementuc

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// onboardingAnnexGeneration binds a discrete legal successor to one scoped
// current policy observation and the immutable governing predecessor.
type onboardingAnnexGeneration struct {
	HeadID model.AgreementID
	Terms  pointAnnexDraftSnapshot
}

func (a *MerchantAccess) lockOnboardingAnnexGeneration(ctx context.Context, tx repo.Tx, sources PointAnnexDraftSources, in EnsureOnboardingAnnexInput, profileID model.MerchantProfileID) (onboardingAnnexGeneration, error) {
	var out onboardingAnnexGeneration
	profilesQ := a.uc.merchantProfiles.Tx(tx)
	profile, err := profilesQ.LockByMerchantID(ctx, in.MerchantID)
	if err != nil {
		return out, err
	}
	if profile.ID != profileID || profile.ExternalMerchantID != in.MerchantID {
		return out, cerr.ResourceNotFound(model.ErrPointTermsNotCovered)
	}
	if in.Fence != nil {
		if err := in.Fence(ctx, tx); err != nil {
			return out, err
		}
	}
	if err := a.uc.RequireGoverningOnboardingMaster(ctx, tx, profileID); err != nil {
		return out, err
	}
	q := a.uc.agreements.Tx(tx)
	master, err := q.FindGoverningHead(ctx, model.Agreement{AgreementType: model.MerchantMasterAgreementType, MerchantProfileID: &profileID})
	if err != nil {
		return out, err
	}
	if master.ID != in.MasterID {
		return out, cerr.Conflict(model.ErrPointTermsNotCovered)
	}
	pointQ := sources.Points.Tx(tx)
	point, err := pointQ.GetByID(ctx, profileID, in.Scope.AcceptancePointID)
	if err != nil {
		return out, err
	}
	return a.onboardingAnnexGenerationForLockedPoint(
		ctx,
		tx,
		sources,
		in,
		profileID,
		point,
		master,
	)
}

// onboardingAnnexGenerationForLockedPoint reuses only the already fenced
// merchant, governing Master and Point. Every plan still reads its own
// governing Annex, approval, exact version and current governed terms.
func (a *MerchantAccess) onboardingAnnexGenerationForLockedPoint(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	in EnsureOnboardingAnnexInput,
	profileID model.MerchantProfileID,
	point model.MerchantAcceptancePoint,
	master model.Agreement,
) (onboardingAnnexGeneration, error) {
	q := a.uc.agreements.Tx(tx)
	pointQ := sources.Points.Tx(tx)
	readers := pointAnnexPlanReaders(tx, sources)
	readers.head = q.FindGoverningHead
	readers.eligibility = pointQ.LatestEligibility
	return a.readOnboardingAnnexGeneration(ctx, tx, sources, in, profileID, point, master, readers)
}

func (a *MerchantAccess) readOnboardingAnnexGeneration(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	in EnsureOnboardingAnnexInput,
	profileID model.MerchantProfileID,
	point model.MerchantAcceptancePoint,
	master model.Agreement,
	readers pointCommercialEvidenceReaders,
) (onboardingAnnexGeneration, error) {
	var out onboardingAnnexGeneration
	draft := model.Agreement{
		AgreementType: model.AcceptancePointCommercialAnnexAgreementType, PartyType: model.MerchantAgreementPartyType,
		MerchantProfileID: &profileID, AcceptancePointID: &point.ID, MasterAgreementID: &master.ID,
		AnnexPlanID: &in.Scope.PlanID, AnnexPlanVersionID: &in.Scope.PlanVersionID,
		Status: model.DraftAgreementStatus, ChangeKind: model.InitialAgreementChange,
	}
	head, err := readers.head(ctx, draft)
	if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return out, err
	}
	out.HeadID = head.ID
	out.Terms, err = pointAnnexDraftTermsWithReaders(ctx, tx, sources, ReservePointAnnexDraftInput{Scope: in.Scope, ExpectedApproval: in.ApprovalRevision}, draft, point, master, a.uc.clock.Now().UTC(), readers)
	return out, err
}

// An issued pending document must exactly match its immutable offer. An
// effective agreement remains reusable when its accepted financial terms
// still cover the current policy; stricter live safety limits remain enforced.
func reusableOnboardingAnnex(agreement model.Agreement, generation onboardingAnnexGeneration, at time.Time) bool {
	var frozen pointAnnexDraftSnapshot
	if json.Unmarshal(agreement.TermsSnapshot, &frozen) != nil || frozen.Validate() != nil || len(frozen.Rows) != 1 || len(generation.Terms.Rows) != 1 {
		return false
	}
	if agreement.GoverningSince == nil {
		if (agreement.Status != model.DraftAgreementStatus && agreement.Status != model.PendingAcceptanceAgreementStatus) || (agreement.ValidTo != nil && !at.Before(*agreement.ValidTo)) {
			return false
		}
		if agreement.PredecessorID == nil && !generation.HeadID.IsZero() || agreement.PredecessorID != nil && *agreement.PredecessorID != generation.HeadID {
			return false
		}
		return reflect.DeepEqual(frozen, generation.Terms)
	}
	if agreement.ID != generation.HeadID || !agreement.IsEffectiveAt(at) {
		return false
	}
	accepted, current := frozen.Rows[0], generation.Terms.Rows[0]
	return frozen.Currency == generation.Terms.Currency && frozen.ApprovalRevision == generation.Terms.ApprovalRevision &&
		accepted.PlanID == current.PlanID && accepted.PlanVersionID == current.PlanVersionID && accepted.Channel == current.Channel &&
		accepted.AllowsFinancialTerms(current.CommissionAtIssueBPS, current.SettlementSchedule)
}
