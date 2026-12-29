package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PreparePointTermsConsentTx validates an explicit V1 acknowledgment under
// the verified merchant-wide workspace. Any writer must persist consent in
// this same transaction. The formal signing API does not use it, and this
// method never writes or activates an agreement.
func (a *MerchantAccess) PreparePointTermsConsentTx(
	ctx context.Context,
	tx repo.Tx,
	points repo.MerchantAcceptancePoint,
	merchantID model.ExternalMerchantID,
	ack model.PointTermsAcknowledgment,
) (model.PointTermsConsentDraft, error) {
	const op = "agreementuc.MerchantAccess.PreparePointTermsConsentTx"

	if err := authorizeMerchantWorkspace(ctx, merchantID, permission.AgreementsAcceptMerchant); err != nil {
		return model.PointTermsConsentDraft{}, err
	}

	if ack.AgreementID.IsZero() || !ack.Accepted {
		return model.PointTermsConsentDraft{}, cerr.InvalidArgument(model.ErrPointTermsConsentRequired)
	}

	merchantProfilesQ := a.merchantProfile.Tx(tx)
	agreementsQ := a.uc.agreements.Tx(tx)

	profile, err := merchantProfilesQ.LockByMerchantID(ctx, merchantID)
	if err != nil {
		return model.PointTermsConsentDraft{}, fmt.Errorf("%s: lock merchant: %w", op, err)
	}

	candidate, err := agreementsQ.GetByID(ctx, ack.AgreementID)
	if err != nil {
		return model.PointTermsConsentDraft{}, fmt.Errorf("%s: read agreement scope: %w", op, err)
	}

	if !merchantPointConsentScope(candidate, profile.ID) {
		return model.PointTermsConsentDraft{}, cerr.ResourceNotFound(model.ErrPointTermsConsentRequired)
	}

	var pointQ repo.MerchantAcceptancePointTxQueryer
	var point *model.MerchantAcceptancePoint
	var master *model.Agreement
	if candidate.AgreementType == model.AcceptancePointCommercialAnnexAgreementType {
		if points == nil {
			return model.PointTermsConsentDraft{}, cerr.InternalError(fmt.Errorf("%s: point repository is required", op))
		}

		pointQ = points.Tx(tx)
		storedPoint, lookupErr := pointQ.GetByID(ctx, profile.ID, *candidate.AcceptancePointID)
		if lookupErr != nil {
			return model.PointTermsConsentDraft{}, fmt.Errorf("%s: read scoped point: %w", op, lookupErr)
		}

		// Locks follow the same order as checkout legal validation: Merchant,
		// Master, Annex. The Merchant fence also serializes point lifecycle.
		storedMaster, lockErr := agreementsQ.LockByID(ctx, *candidate.MasterAgreementID)
		if lockErr != nil {
			return model.PointTermsConsentDraft{}, fmt.Errorf("%s: lock governing master: %w", op, lockErr)
		}

		point, master = &storedPoint, &storedMaster
	}

	locked, err := agreementsQ.LockByID(ctx, ack.AgreementID)
	if err != nil {
		return model.PointTermsConsentDraft{}, fmt.Errorf("%s: lock exact agreement: %w", op, err)
	}

	if !merchantPointConsentScope(locked, profile.ID) || locked.AgreementType != candidate.AgreementType {
		return model.PointTermsConsentDraft{}, cerr.ResourceNotFound(model.ErrPointTermsConsentRequired)
	}

	if point != nil {
		var terms pointAnnexDraftSnapshot
		if json.Unmarshal(locked.TermsSnapshot, &terms) != nil || len(terms.Rows) != 1 || terms.ApprovalRevision < 1 || terms.Rows[0].PlanID.IsZero() || terms.Rows[0].PlanVersionID.IsZero() {
			return model.PointTermsConsentDraft{}, cerr.Conflict(model.ErrPointTermsNotCovered)
		}

		scope := model.PointEligibilityScope{MerchantProfileID: profile.ID, AcceptancePointID: point.ID, PlanID: terms.Rows[0].PlanID, PlanVersionID: terms.Rows[0].PlanVersionID}
		grant, err := pointQ.LatestEligibility(ctx, scope)
		if err != nil {
			return model.PointTermsConsentDraft{}, err
		}

		if grant.Scope != scope || !grant.Status.IsApproved() || grant.Revision != terms.ApprovalRevision {
			return model.PointTermsConsentDraft{}, cerr.Conflict(model.ErrPointTermsNotCovered)
		}
	}

	auth, _ := permission.FromContext(ctx) // Verified by authorizeMerchantWorkspace.
	draft, err := locked.PreparePointTermsConsent(ack, profile.ID, auth.SubjectID, a.uc.clock.Now().UTC(), point, master)
	if err != nil {
		return model.PointTermsConsentDraft{}, pointConsentError(err)
	}

	return draft, nil
}

func merchantPointConsentScope(a model.Agreement, profileID model.MerchantProfileID) bool {
	if a.PartyType != model.MerchantAgreementPartyType || a.MerchantProfileID == nil ||
		*a.MerchantProfileID != profileID || a.Status == model.DraftAgreementStatus {
		return false
	}

	switch a.AgreementType {
	case model.MerchantMasterAgreementType:
		return a.AcceptancePointID == nil && a.MasterAgreementID == nil

	case model.AcceptancePointCommercialAnnexAgreementType:
		return a.AcceptancePointID != nil && !a.AcceptancePointID.IsZero() &&
			a.MasterAgreementID != nil && !a.MasterAgreementID.IsZero() && *a.MasterAgreementID != a.ID

	default:
		return false
	}
}
