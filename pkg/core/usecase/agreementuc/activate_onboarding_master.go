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

// ActivateOnboardingMaster is the internal system-policy activation step for
// an automatically issued Master. A merchant cannot generate consent with this
// command or approve a manual issuance. Activation records a system Decision
// after the independently persisted contracting party acknowledgment and current
// authoritative legal evidence have been verified by the shared activation flow.
func (a *MerchantAccess) ActivateOnboardingMaster(
	ctx context.Context,
	merchant model.ExternalMerchantID,
	agreementID model.AgreementID,
	fence repo.OnboardingApplicationFence,
) (Output, error) {
	const op = "agreementuc.MerchantAccess.ActivateOnboardingMaster"

	if err := authorizeMerchantWorkspace(ctx, merchant, permission.MerchantParticipationsSubmitMerchant); err != nil {
		return Output{}, err
	}

	auth, _ := permission.FromContext(ctx)
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() {
		return Output{}, cerr.Forbidden(fmt.Errorf("%s: verified tenant and context are required", op))
	}

	return a.activateOnboardingMaster(ctx, merchant, agreementID, fence)
}

// ResumeAcceptedOnboardingMaster is a system-only continuation. It reads the
// durable consent and requires the exact sealed-application transaction fence.
func (a *MerchantAccess) ResumeAcceptedOnboardingMaster(
	ctx context.Context,
	merchant model.ExternalMerchantID,
	agreementID model.AgreementID,
	fence repo.OnboardingApplicationFence,
) (Output, error) {
	if fence == nil {
		return Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	return a.activateOnboardingMaster(ctx, merchant, agreementID, fence)
}

func (a *MerchantAccess) activateOnboardingMaster(
	ctx context.Context,
	merchant model.ExternalMerchantID,
	agreementID model.AgreementID,
	fence repo.OnboardingApplicationFence,
) (Output, error) {
	const op = "agreementuc.MerchantAccess.activateOnboardingMaster"

	if merchant.IsZero() || agreementID.IsZero() {
		return Output{}, cerr.InvalidArgument(model.ErrPointTermsConsentRequired)
	}

	profileID, found, err := a.profileID(ctx, op, merchant)
	if err != nil {
		return Output{}, err
	}

	if !found || profileID.IsZero() {
		return Output{}, cerr.ResourceNotFound(model.ErrPointTermsConsentRequired)
	}

	var agreement model.Agreement
	var consent model.MerchantOnboardingConsent
	err = a.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := a.uc.agreements.Tx(tx)
			var readErr error
			agreement, readErr = q.GetByID(ctx, agreementID)
			if readErr != nil {
				return readErr
			}

			if agreement.AgreementType != model.MerchantMasterAgreementType || !merchantPointConsentScope(agreement, profileID) {
				return cerr.ResourceNotFound(model.ErrPointTermsConsentRequired)
			}

			if agreement.IsEffectiveAt(a.uc.clock.Now().UTC()) && agreement.GoverningSince != nil {
				return nil
			}

			if agreement.Status != model.PendingAcceptanceAgreementStatus || agreement.GenerationCommandID == nil ||
				*agreement.GenerationCommandID != automaticMasterCommandID(profileID) {
				return cerr.Conflict(model.ErrPointTermsConsentRequired)
			}

			consent, readErr = q.GetMerchantOnboardingConsent(ctx, agreement.ID)
			if cerr.IsCode(readErr, cerr.CodeResourceNotFound) {
				return cerr.Conflict(model.ErrPointTermsConsentRequired)
			}

			return readErr
		})
	})
	if err != nil {
		return Output{}, err
	}

	if agreement.IsEffectiveAt(a.uc.clock.Now().UTC()) && agreement.GoverningSince != nil {
		if err := a.verifyReusableOnboardingAgreement(ctx, agreement); err != nil {
			return Output{}, err
		}

		return Output{Agreement: agreement, Replayed: true}, nil
	}

	actor := agreementActorFromConsent(consent)
	if !actor.valid() || consent.CommandID == uuid.Nil {
		return Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	command := uuid.NewSHA1(agreement.ID.UUID(), []byte("bnpl:onboarding:master:activate:v1:"+consent.CommandID.String()))
	return a.uc.activateMerchantMaster(ctx, ActivateMerchantMasterInput{
		CommandID: command, AgreementID: agreement.ID, ConsentCommandID: consent.CommandID,
	}, actor, &profileID, model.SystemDecisionActorType, fence)
}
