package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// BindOnboardingPoint is the internal progression step for an exact sealed
// application after governing Master consent. It only creates a pending point,
// never an Outlet, commercial approval, link, or financial commitment.
func (u *OnboardingDrafts) BindOnboardingPoint(
	ctx context.Context,
	profiles repo.MerchantProfile,
	points repo.MerchantAcceptancePoint,
	requireMaster func(context.Context, repo.Tx, model.MerchantProfileID) error,
	draftID model.MerchantOnboardingDraftID,
	revision int64,
	fence repo.OnboardingApplicationFence,
) (model.MerchantAcceptancePoint, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.BindOnboardingPoint"
	auth, _ := permission.FromContext(ctx)
	owner, err := wizardMerchantFromAuth(ctx, op, auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return model.MerchantAcceptancePoint{}, err
	}
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() {
		return model.MerchantAcceptancePoint{}, cerr.Forbidden(fmt.Errorf("%s: tenant and context are required", op))
	}
	return u.bindOnboardingPoint(ctx, profiles, points, requireMaster, draftID, revision, fence, owner,
		onboardingCommandActor{SubjectID: auth.SubjectID, Tenant: auth.TenantID, Context: auth.ContextID})
}

// ResumeOnboardingPointBinding uses a previously committed Master consent and
// an exact worker/application fence, without inventing an authenticated caller.
func (u *OnboardingDrafts) ResumeOnboardingPointBinding(
	ctx context.Context, profiles repo.MerchantProfile, points repo.MerchantAcceptancePoint,
	requireMaster func(context.Context, repo.Tx, model.MerchantProfileID) error,
	draftID model.MerchantOnboardingDraftID, revision int64,
	fence repo.OnboardingApplicationFence, owner model.ExternalMerchantID, consent model.MerchantOnboardingConsent,
) (model.MerchantAcceptancePoint, error) {
	if fence == nil || owner.IsZero() || consent.CommandID == uuid.Nil || consent.Actor.IsZero() ||
		consent.Tenant.IsZero() || consent.Context.IsZero() {
		return model.MerchantAcceptancePoint{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	return u.bindOnboardingPoint(ctx, profiles, points, requireMaster, draftID, revision, fence, owner,
		onboardingCommandActor{SubjectID: consent.Actor, Tenant: consent.Tenant, Context: consent.Context})
}

func (u *OnboardingDrafts) bindOnboardingPoint(
	ctx context.Context, profiles repo.MerchantProfile, points repo.MerchantAcceptancePoint,
	requireMaster func(context.Context, repo.Tx, model.MerchantProfileID) error,
	draftID model.MerchantOnboardingDraftID, revision int64,
	fence repo.OnboardingApplicationFence, owner model.ExternalMerchantID, auth onboardingCommandActor,
) (model.MerchantAcceptancePoint, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.bindOnboardingPoint"

	if requireMaster == nil || profiles == nil || points == nil {
		return model.MerchantAcceptancePoint{}, cerr.ServiceUnavailable(fmt.Errorf("%s: point onboarding sources are required", op))
	}
	if draftID.IsZero() || revision < 1 {
		return model.MerchantAcceptancePoint{}, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}
	commandID := uuid.NewSHA1(draftID.UUID(), []byte(fmt.Sprintf("bnpl:onboarding:bind-point:v1:%d:%s:%s:%s", revision, auth.SubjectID, auth.Tenant, auth.Context)))
	return u.bindSealedPoint(ctx, profiles, points, BindOnboardingPointInput{
		CommandID: commandID, MerchantID: owner, DraftID: draftID, DraftRevision: revision,
	}, auth, requireMaster, fence)
}
