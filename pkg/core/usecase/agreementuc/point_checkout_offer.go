package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// PointCheckoutEvidence records the two distinct legal acknowledgments,
// exact checkout source and scoped commercial policies. It is not admission.
type PointCheckoutEvidence struct {
	Offer             model.PointCheckoutOfferFreeze
	Legal             PointCheckoutLegalEvidence
	FinancialPolicies []policymanagementuc.EvidenceInput
}

// LockPointCheckoutEvidence composes the existing point-specific fences
// inside the caller's transaction. It never writes a Decision or Contract
// and never marks an unavailable checkout operational.
func (uc *UseCase) LockPointCheckoutEvidence(
	ctx context.Context,
	tx repo.Tx,
	checkout repo.CheckoutSessionPointTxQueryer,
	sources PointAnnexDraftSources,
	expected model.PointCheckoutSource,
) (PointCheckoutEvidence, error) {
	const op = "agreementuc.UseCase.LockPointCheckoutEvidence"

	if checkout == nil || sources.Points == nil || sources.Plans == nil || sources.Policies == nil {
		return PointCheckoutEvidence{}, cerr.InternalError(fmt.Errorf("%s: point checkout evidence sources are required", op))
	}

	source, err := checkout.LockPointOfferSource(ctx, expected)
	if err != nil {
		return PointCheckoutEvidence{}, pointLegalReadError(op, "lock exact checkout source", err)
	}

	if source != expected {
		return PointCheckoutEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	q := uc.agreements.Tx(tx)
	annexHead, err := q.FindGoverningHead(ctx, model.Agreement{
		AgreementType:     model.AcceptancePointCommercialAnnexAgreementType,
		MerchantProfileID: &source.MerchantProfileID, AcceptancePointID: &source.AcceptancePointID,
	})
	if err != nil {
		return PointCheckoutEvidence{}, pointLegalReadError(op, "find governing Annex", err)
	}

	if annexHead.MasterAgreementID == nil || annexHead.MasterAgreementID.IsZero() {
		return PointCheckoutEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	master, err := q.LockByID(ctx, *annexHead.MasterAgreementID)
	if err != nil {
		return PointCheckoutEvidence{}, pointLegalReadError(op, "lock governing Master", err)
	}

	annex, err := q.LockByID(ctx, annexHead.ID)
	if err != nil {
		return PointCheckoutEvidence{}, pointLegalReadError(op, "lock governing Annex", err)
	}

	pointQ := sources.Points.Tx(tx)
	point, err := pointQ.GetByID(ctx, source.MerchantProfileID, source.AcceptancePointID)
	if err != nil {
		return PointCheckoutEvidence{}, err
	}

	var frozen pointAnnexDraftSnapshot
	if err := json.Unmarshal(annex.TermsSnapshot, &frozen); err != nil || frozen.Validate() != nil ||
		len(frozen.Rows) != 1 || frozen.ApprovalRevision < 1 {
		return PointCheckoutEvidence{}, model.ErrPointTermsNotCovered
	}

	row := frozen.Rows[0]
	eligibility := model.PointEligibilityScope{
		MerchantProfileID: source.MerchantProfileID, AcceptancePointID: source.AcceptancePointID,
		PlanID: row.PlanID, PlanVersionID: row.PlanVersionID,
	}
	grant, err := pointQ.LatestEligibility(ctx, eligibility)
	if err != nil {
		return PointCheckoutEvidence{}, pointLegalReadError(op, "load exact eligibility", err)
	}

	if grant.Scope != eligibility || !grant.Status.IsApproved() || grant.Revision != frozen.ApprovalRevision {
		return PointCheckoutEvidence{}, model.ErrPointTermsNotCovered
	}

	planQ := sources.Plans.Tx(tx)
	plan, err := planQ.LockByID(ctx, row.PlanID)
	if err != nil {
		return PointCheckoutEvidence{}, err
	}

	version, err := planQ.GetVersion(ctx, plan.ID, row.PlanVersionID)
	if err != nil {
		return PointCheckoutEvidence{}, err
	}

	if plan.Status != model.ActiveFinancingPlanStatus || plan.CurrentVersion != version.Version || !version.IsPublished() {
		return PointCheckoutEvidence{}, model.ErrPointTermsNotCovered
	}

	current, selected, err := sources.Policies.CurrentPointFinancialTerms(ctx, tx, point, plan.Code)
	if err != nil {
		return PointCheckoutEvidence{}, err
	}

	check := model.PointCommercialCheck{
		Point: point, Master: master, Plan: version, Current: current, At: uc.clock.Now().UTC(),
		PlanGrant: model.PointPlanEligibility{
			MerchantProfileID: eligibility.MerchantProfileID, AcceptancePointID: eligibility.AcceptancePointID,
			PlanVersionID: eligibility.PlanVersionID, Status: grant.Status,
		},
		ChannelGrant: model.PointChannelEligibility{
			MerchantProfileID: eligibility.MerchantProfileID, AcceptancePointID: eligibility.AcceptancePointID,
			Channel: model.PaymentLinkPurchaseChannel, Status: grant.Status,
		},
	}
	offer, err := annex.PreparePointCheckoutOffer(source, check)
	if err != nil {
		return PointCheckoutEvidence{}, err
	}

	legal, err := uc.LockPointCheckoutLegalEvidence(ctx, tx, offer)
	if err != nil {
		return PointCheckoutEvidence{}, err
	}

	return PointCheckoutEvidence{Offer: offer, Legal: legal, FinancialPolicies: selected}, nil
}
