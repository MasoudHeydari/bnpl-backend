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
	return uc.lockPointCheckoutEvidence(ctx, tx, checkout, sources, expected, nil)
}

// LockPointCheckoutEvidenceForPlan evaluates an explicit buyer choice without
// persisting it. The session, live link, consent, policy and plan are fenced
// with the same authority used for an already persisted selection.
func (uc *UseCase) LockPointCheckoutEvidenceForPlan(ctx context.Context, tx repo.Tx, checkout repo.CheckoutSessionPointTxQueryer, sources PointAnnexDraftSources, expected model.PointCheckoutSource, selection model.PointActivationPlanSelection) (PointCheckoutEvidence, error) {
	if !selection.IsValid() {
		return PointCheckoutEvidence{}, cerr.InvalidArgument(model.ErrPointTermsNotCovered)
	}
	return uc.lockPointCheckoutEvidence(ctx, tx, checkout, sources, expected, &selection)
}

func (uc *UseCase) lockPointCheckoutEvidence(ctx context.Context, tx repo.Tx, checkout repo.CheckoutSessionPointTxQueryer, sources PointAnnexDraftSources, expected model.PointCheckoutSource, requested *model.PointActivationPlanSelection) (PointCheckoutEvidence, error) {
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

	var selection model.PointActivationPlanSelection
	if requested != nil {
		selection = *requested
	} else {
		reader, ok := checkout.(repo.PointCheckoutPlanTxQueryer)
		if !ok {
			return PointCheckoutEvidence{}, cerr.InternalError(fmt.Errorf("%s: checkout plan reader is required", op))
		}
		selection, err = reader.ReadPointCheckoutPlan(ctx, source)
		if err != nil {
			return PointCheckoutEvidence{}, pointLegalReadError(op, "read immutable checkout plan", err)
		}
	}

	terms, err := uc.lockPointCommercialInputs(
		ctx,
		tx,
		sources,
		source.MerchantProfileID,
		source.AcceptancePointID,
		selection,
	)
	if err != nil {
		return PointCheckoutEvidence{}, err
	}

	offer, err := terms.annex.PreparePointCheckoutOffer(source, terms.check)
	if err != nil {
		return PointCheckoutEvidence{}, err
	}

	legal, err := uc.LockPointCheckoutLegalEvidence(ctx, tx, offer)
	if err != nil {
		return PointCheckoutEvidence{}, err
	}

	return PointCheckoutEvidence{Offer: offer, Legal: legal, FinancialPolicies: terms.policies}, nil
}

type pointCommercialInputs struct {
	annex            model.Agreement
	check            model.PointCommercialCheck
	approvalRevision int64
	policies         []policymanagementuc.EvidenceInput
}

// lockPointCommercialInputs loads current approved facts without requiring
// there to be a customer, a payment link or a checkout session yet.
func (uc *UseCase) lockPointCommercialInputs(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	profileID model.MerchantProfileID,
	pointID model.MerchantAcceptancePointID,
	selection model.PointActivationPlanSelection,
) (pointCommercialInputs, error) {
	const op = "agreementuc.UseCase.lockPointCommercialInputs"

	scope := model.Agreement{
		AgreementType:     model.AcceptancePointCommercialAnnexAgreementType,
		MerchantProfileID: &profileID, AcceptancePointID: &pointID,
	}
	// Only a prepared shadow checkout may lack a stored publication plan.
	// Its governing head query rejects ambiguity between multiple Plans.
	if selection != (model.PointActivationPlanSelection{}) && !selection.IsValid() {
		return pointCommercialInputs{}, model.ErrPointTermsNotCovered
	}
	if selection.IsValid() {
		scope.AnnexPlanID = &selection.PlanID
	}

	q := uc.agreements.Tx(tx)
	annexHead, err := q.FindGoverningHead(ctx, scope)
	if err != nil {
		return pointCommercialInputs{}, pointLegalReadError(op, "find governing Annex", err)
	}

	if annexHead.MasterAgreementID == nil || annexHead.MasterAgreementID.IsZero() {
		return pointCommercialInputs{}, ErrPointCheckoutLegalEvidenceRequired
	}

	master, err := q.LockByID(ctx, *annexHead.MasterAgreementID)
	if err != nil {
		return pointCommercialInputs{}, pointLegalReadError(op, "lock governing Master", err)
	}

	annex, err := q.LockByID(ctx, annexHead.ID)
	if err != nil {
		return pointCommercialInputs{}, pointLegalReadError(op, "lock governing Annex", err)
	}

	pointQ := sources.Points.Tx(tx)
	point, err := pointQ.GetByID(ctx, profileID, pointID)
	if err != nil {
		return pointCommercialInputs{}, err
	}

	if point.ID != pointID || point.MerchantProfileID != profileID {
		return pointCommercialInputs{}, model.ErrPointTermsNotCovered
	}

	var frozen pointAnnexDraftSnapshot
	if err := json.Unmarshal(annex.TermsSnapshot, &frozen); err != nil || frozen.Validate() != nil ||
		len(frozen.Rows) != 1 || frozen.ApprovalRevision < 1 {
		return pointCommercialInputs{}, model.ErrPointTermsNotCovered
	}

	row := frozen.Rows[0]
	if selection.IsValid() &&
		(row.PlanID != selection.PlanID || row.PlanVersionID != selection.PlanVersionID) {
		return pointCommercialInputs{}, model.ErrPointTermsNotCovered
	}

	eligibility := model.PointEligibilityScope{
		MerchantProfileID: profileID, AcceptancePointID: pointID,
		PlanID: row.PlanID, PlanVersionID: row.PlanVersionID,
	}
	grant, err := pointQ.LatestEligibility(ctx, eligibility)
	if err != nil {
		return pointCommercialInputs{}, pointLegalReadError(op, "load exact eligibility", err)
	}

	if grant.Scope != eligibility || !grant.Status.IsApproved() || grant.Revision != frozen.ApprovalRevision {
		return pointCommercialInputs{}, model.ErrPointTermsNotCovered
	}

	if point.Status == model.ActiveAcceptancePointStatus {
		control, err := pointQ.PlanControl(ctx, profileID, pointID, row.PlanID)
		if err != nil {
			return pointCommercialInputs{}, err
		}

		if control.Blocked() {
			return pointCommercialInputs{}, cerr.Conflict(model.ErrPointTermsNotCovered)
		}
	}

	planQ := sources.Plans.Tx(tx)
	plan, err := planQ.LockByID(ctx, row.PlanID)
	if err != nil {
		return pointCommercialInputs{}, err
	}

	version, err := planQ.GetVersion(ctx, plan.ID, row.PlanVersionID)
	if err != nil {
		return pointCommercialInputs{}, err
	}

	if plan.Status != model.ActiveFinancingPlanStatus || plan.CurrentVersion != version.Version || !version.IsPublished() {
		return pointCommercialInputs{}, model.ErrPointTermsNotCovered
	}

	current, selected, err := sources.Policies.CurrentPointFinancialTerms(ctx, tx, point, plan.Code)
	if err != nil {
		return pointCommercialInputs{}, err
	}

	check := model.PointCommercialCheck{
		Point: point, Master: master, Plan: version, CreditKind: plan.CreditKind, Current: current, At: uc.clock.Now().UTC(),
		PlanGrant: model.PointPlanEligibility{
			MerchantProfileID: eligibility.MerchantProfileID, AcceptancePointID: eligibility.AcceptancePointID,
			PlanVersionID: eligibility.PlanVersionID, Status: grant.Status,
		},
		ChannelGrant: model.PointChannelEligibility{
			MerchantProfileID: eligibility.MerchantProfileID, AcceptancePointID: eligibility.AcceptancePointID,
			Channel: model.PaymentLinkPurchaseChannel, Status: grant.Status,
		},
	}
	return pointCommercialInputs{annex: annex, check: check, approvalRevision: grant.Revision, policies: selected}, nil
}
