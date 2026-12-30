package agreementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ActivateOnboardingAnnex advances an automatically issued Annex only after the
// exact contracting-party acknowledgment. New purchase and Point activation
// are separate operations and retain their current legal and commercial gates.
func (a *MerchantAccess) ActivateOnboardingAnnex(ctx context.Context, sources PointAnnexDraftSources, merchant model.ExternalMerchantID, id model.AgreementID, fence repo.OnboardingApplicationFence) (Output, error) {
	const op = "agreementuc.MerchantAccess.ActivateOnboardingAnnex"
	if err := authorizeMerchantWorkspace(ctx, merchant, permission.MerchantParticipationsSubmitMerchant); err != nil {
		return Output{}, err
	}
	auth, _ := permission.FromContext(ctx)
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() {
		return Output{}, cerr.Forbidden(fmt.Errorf("%s: verified tenant and context are required", op))
	}
	return a.activateOnboardingAnnex(ctx, sources, merchant, id, fence)
}

// ResumeAcceptedOnboardingAnnex consumes only existing durable consent, never
// session credentials or caller-supplied approval, and requires an application fence.
func (a *MerchantAccess) ResumeAcceptedOnboardingAnnex(
	ctx context.Context,
	sources PointAnnexDraftSources,
	merchant model.ExternalMerchantID,
	id model.AgreementID,
	fence repo.OnboardingApplicationFence,
) (Output, error) {
	if fence == nil {
		return Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	return a.activateOnboardingAnnex(ctx, sources, merchant, id, fence)
}

func (a *MerchantAccess) activateOnboardingAnnex(
	ctx context.Context,
	sources PointAnnexDraftSources,
	merchant model.ExternalMerchantID,
	id model.AgreementID,
	fence repo.OnboardingApplicationFence,
) (Output, error) {
	const op = "agreementuc.MerchantAccess.activateOnboardingAnnex"

	if merchant.IsZero() || id.IsZero() {
		return Output{}, cerr.InvalidArgument(model.ErrPointTermsConsentRequired)
	}
	profileID, found, err := a.profileID(ctx, op, merchant)
	if err != nil {
		return Output{}, err
	}
	if !found || profileID.IsZero() {
		return Output{}, cerr.ResourceNotFound(model.ErrPointTermsConsentRequired)
	}
	var annex model.Agreement
	var consent model.MerchantOnboardingConsent
	err = a.uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		profilesQ := a.uc.merchantProfiles.Tx(tx)
		profile, err := profilesQ.LockByMerchantID(ctx, merchant)
		if err != nil {
			return err
		}
		if profile.ID != profileID || profile.ExternalMerchantID != merchant {
			return cerr.ResourceNotFound(model.ErrPointTermsConsentRequired)
		}
		q := a.uc.agreements.Tx(tx)
		annex, err = q.GetByID(ctx, id)
		if err != nil {
			return err
		}
		if annex.AgreementType != model.AcceptancePointCommercialAnnexAgreementType || annex.MerchantProfileID == nil || *annex.MerchantProfileID != profileID {
			return cerr.ResourceNotFound(model.ErrPointTermsConsentRequired)
		}
		if annex.IsEffectiveAt(a.uc.clock.Now().UTC()) && annex.GoverningSince != nil {
			return nil
		}
		if !pointAnnexWithStatus(annex, model.PendingAcceptanceAgreementStatus) {
			return cerr.Conflict(model.ErrPointTermsConsentRequired)
		}
		if err := a.uc.requireAutomaticAnnexReservation(ctx, tx, annex, profileID); err != nil {
			return err
		}
		consent, err = q.GetMerchantOnboardingConsent(ctx, id)
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return cerr.Conflict(model.ErrPointTermsConsentRequired)
		}
		return err
	})
	if err != nil {
		return Output{}, err
	}
	if annex.IsEffectiveAt(a.uc.clock.Now().UTC()) && annex.GoverningSince != nil {
		if err := a.verifyReusableOnboardingAgreement(ctx, annex); err != nil {
			return Output{}, err
		}
		return Output{Agreement: annex, Replayed: true}, nil
	}
	actor := agreementActorFromConsent(consent)
	if !actor.valid() || consent.CommandID == uuid.Nil {
		return Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	commandID := uuid.NewSHA1(id.UUID(), []byte("bnpl:onboarding:annex:activate:v1:"+consent.CommandID.String()))
	return a.uc.activatePointAnnexWithAuthority(ctx, sources, ActivatePointAnnexInput{CommandID: commandID, AgreementID: id, ConsentCommandID: consent.CommandID}, actor, &profileID, fence)
}
