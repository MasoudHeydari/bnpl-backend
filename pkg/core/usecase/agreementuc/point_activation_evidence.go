package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// PointActivationEvidence identifies the local approvals and documents which a
// point activation command must fence. It is not approval to sell: workspace,
// current provider evidence and the local lifecycle write are separate.
type PointActivationEvidence struct {
	Point                  model.MerchantAcceptancePoint
	Master                 model.PointOfferAgreementFreeze
	Annex                  model.PointOfferAgreementFreeze
	Legal                  PointCheckoutLegalEvidence
	PlanVersionID          model.FinancingPlanVersionID
	ApprovalRevision       int64
	CommissionPolicy       model.AgreementPolicyRef
	SettlementPolicy       model.AgreementPolicyRef
	FinancialPolicies      []policymanagementuc.EvidenceInput
	AcceptedPurchaseLimits model.PointPurchaseLimits
	CurrentPurchaseLimits  model.PointPurchaseLimits
}

// LockPointActivationEvidence proves the local legal and commercial conditions
// for the exact merchant and point in the caller's transaction. No buyer,
// payment link, checkout session or remote I/O is needed. It writes nothing.
func (uc *UseCase) LockPointActivationEvidence(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	scope model.MerchantPointPaymentLinkScope,
	selection model.PointActivationPlanSelection,
) (PointActivationEvidence, error) {
	return uc.lockPointLocalEvidence(ctx, tx, sources, scope, model.PendingReadinessAcceptancePointStatus, selection)
}

// lockPointLocalEvidence shares exact local approval and receipt checks. The
// required lifecycle state is chosen by the trusted caller, not an HTTP input.
func (uc *UseCase) lockPointLocalEvidence(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	scope model.MerchantPointPaymentLinkScope,
	requiredStatus model.MerchantAcceptancePointStatus,
	selection model.PointActivationPlanSelection,
) (PointActivationEvidence, error) {
	const op = "agreementuc.UseCase.lockPointLocalEvidence"

	if tx == nil || sources.Points == nil || sources.Plans == nil || sources.Policies == nil {
		return PointActivationEvidence{}, cerr.InternalError(fmt.Errorf("%s: point activation evidence sources are required", op))
	}

	if !selection.IsValid() {
		return PointActivationEvidence{}, model.ErrPointTermsNotCovered
	}

	if scope.MerchantProfileID.IsZero() || scope.ExternalMerchantID.IsZero() || scope.AcceptancePointID.IsZero() {
		return PointActivationEvidence{}, cerr.InvalidArgument(fmt.Errorf("%s: exact owner and point are required", op))
	}

	merchantProfilesQ := uc.merchantProfiles.Tx(tx)
	profile, err := merchantProfilesQ.LockByID(ctx, scope.MerchantProfileID)
	if err != nil {
		return PointActivationEvidence{}, fmt.Errorf("%s: lock merchant scope: %w", op, err)
	}

	if err := requirePointLocalProfile(profile, scope); err != nil {
		return PointActivationEvidence{}, err
	}

	terms, err := uc.lockPointCommercialInputs(ctx, tx, sources, profile.ID, scope.AcceptancePointID, selection)
	if err != nil {
		return PointActivationEvidence{}, err
	}

	return uc.pointLocalEvidenceFromTerms(ctx, scope, requiredStatus, terms, func(ctx context.Context, master, annex model.PointOfferAgreementFreeze) (PointCheckoutLegalEvidence, error) {
		return uc.lockPointLegalEvidence(ctx, tx, profile.ID, scope.AcceptancePointID, master, annex)
	})
}

func requirePointLocalProfile(profile model.MerchantProfile, scope model.MerchantPointPaymentLinkScope) error {
	const op = "agreementuc.requirePointLocalProfile"
	if profile.ID != scope.MerchantProfileID || profile.ExternalMerchantID != scope.ExternalMerchantID {
		return cerr.ResourceNotFound(fmt.Errorf("%s: point owner does not match", op))
	}
	if !profile.Status.IsValid() || profile.Status.IsTerminal() || profile.Status == model.SuspendedMerchantStatus ||
		profile.Status == model.DeactivatedMerchantStatus {
		return cerr.Conflict(fmt.Errorf("%s: merchant cannot activate the point", op))
	}
	return nil
}

func (uc *UseCase) pointLocalEvidenceFromTerms(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	requiredStatus model.MerchantAcceptancePointStatus,
	terms pointCommercialInputs,
	readLegal func(context.Context, model.PointOfferAgreementFreeze, model.PointOfferAgreementFreeze) (PointCheckoutLegalEvidence, error),
) (PointActivationEvidence, error) {
	const op = "agreementuc.UseCase.pointLocalEvidenceFromTerms"
	point := terms.check.Point
	if point.Status != requiredStatus ||
		point.SalesChannel.ValidateBinding(scope.ExternalMerchantID, point.SalesChannel.ID) != nil {
		return PointActivationEvidence{}, cerr.Conflict(fmt.Errorf("%s: point lifecycle does not allow this command", op))
	}

	accepted, err := terms.annex.RequirePointCommercialTerms(terms.check)
	if err != nil {
		return PointActivationEvidence{}, err
	}

	if accepted.PointLimits == nil || !accepted.PointLimits.Valid() || !terms.check.Current.PurchaseLimits.Valid() {
		return PointActivationEvidence{}, model.ErrPointTermsNotCovered
	}

	master := freezeActivationDocument(terms.check.Master)
	annex := freezeActivationDocument(terms.annex)
	legal, err := readLegal(ctx, master, annex)
	if err != nil {
		return PointActivationEvidence{}, err
	}

	return PointActivationEvidence{
		Point: point, Master: master, Annex: annex, Legal: legal,
		PlanVersionID: terms.check.Plan.ID, ApprovalRevision: terms.approvalRevision, FinancialPolicies: terms.policies,
		AcceptedPurchaseLimits: *accepted.PointLimits, CurrentPurchaseLimits: terms.check.Current.PurchaseLimits,
		CommissionPolicy: terms.check.Current.CommissionPolicy, SettlementPolicy: terms.check.Current.SettlementPolicy,
	}, nil
}

func freezeActivationDocument(a model.Agreement) model.PointOfferAgreementFreeze {
	return model.PointOfferAgreementFreeze{
		ID: a.ID, TemplateID: a.TemplateID, TemplateVersion: a.TemplateVersion, DocumentSHA256: a.DocumentSHA256,
	}
}
