package bootstrap

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// ProcessMerchantOnboardingContinuations composes the existing scoped stage
// sources; the core job owns durable claim and retry orchestration.
func (a *App) ProcessMerchantOnboardingContinuations(ctx context.Context) error {
	job, err := merchantparticipationuc.NewOnboardingContinuationJob(
		a.Pool,
		a.Infrastructure.Clock,
		a.UseCases.DevelopmentOnboardingDrafts,
		merchantparticipationuc.OnboardingContinuationSources{
			Queue:      merchantonboardingdraftrp.New(),
			Agreements: a.Repos.Agreement,
			Profiles:   a.Repos.MerchantProfile,
			Drafts:     merchantonboardingdraftrp.New(),
			Points:     merchantacceptancepointrp.New(),
		},
	)
	if err != nil {
		return err
	}

	return job.Process(ctx, a.resumeOnboardingContinuation)
}

func (a *App) resumeOnboardingContinuation(ctx context.Context, scope merchantparticipationuc.OnboardingContinuationWork) (string, error) {
	const op = "bootstrap.App.resumeOnboardingContinuation"

	drafts := a.UseCases.DevelopmentOnboardingDrafts
	agreements := a.UseCases.MerchantAgreement
	if drafts == nil || agreements == nil || a.UseCases.Agreement == nil {
		return "", cerr.ServiceUnavailable(fmt.Errorf("%s: onboarding services unavailable", op))
	}

	points := merchantacceptancepointrp.New()
	annex := agreementuc.PointAnnexDraftSources{Points: points, Plans: a.Repos.FinancingPlan, Policies: a.UseCases.DevelopmentPointAnnexPolicies}
	fence := scope.Fence

	reader, err := merchantparticipationuc.NewOnboardingWizardReader(a.Pool, a.Infrastructure.Clock, merchantonboardingdraftrp.ReadWizardSnapshot)
	if err != nil {
		return "", err
	}

	reader.UseAnnexTermsEvaluator(func(ctx context.Context, inputs []agreementuc.EnsureOnboardingAnnexInput) (map[model.AgreementID]bool, map[model.FinancingPlanVersionID]bool, error) {
		return agreements.ReadContinuationAnnexReusability(ctx, annex, inputs, fence)
	})
	plans := a.onboardingPlanSources()
	plans.Fence = fence
	review := merchantparticipationuc.OnboardingReviewSources{Profiles: a.Repos.MerchantProfile, ReadSnapshot: merchantonboardingdraftrp.ReadWizardSnapshotTx}
	sources := merchantparticipationuc.OnboardingAdvanceSources{
		ActivateMaster: func(ctx context.Context, owner model.ExternalMerchantID, id model.AgreementID) (agreementuc.Output, error) {
			return agreements.ResumeAcceptedOnboardingMaster(ctx, owner, id, fence)
		},
		BindPoint: func(ctx context.Context, id model.MerchantOnboardingDraftID, revision int64) (model.MerchantAcceptancePoint, error) {
			return drafts.ResumeOnboardingPointBinding(
				ctx, a.Repos.MerchantProfile, points, a.UseCases.Agreement.RequireGoverningOnboardingMaster,
				id, revision, fence, scope.Owner, scope.Master,
			)
		},
		SelectPlans: func(ctx context.Context, id model.MerchantOnboardingDraftID, key uuid.UUID, versions []model.FinancingPlanVersionID) (merchantparticipationuc.OnboardingPlanSelectionOutput, error) {
			if len(versions) != 0 {
				return merchantparticipationuc.OnboardingPlanSelectionOutput{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
			}

			return drafts.ResumeSingletonOnboardingPlan(ctx, plans, id, scope.Owner, scope.Master, key)
		},
		EnsureAnnex: func(ctx context.Context, in agreementuc.EnsureOnboardingAnnexInput) (agreementuc.Output, error) {
			in.Fence = fence
			return agreements.ResumeOnboardingAnnexIssuance(ctx, annex, in, scope.Master)
		},
		ActivateAnnex: func(ctx context.Context, owner model.ExternalMerchantID, id model.AgreementID) (agreementuc.Output, error) {
			return agreements.ResumeAcceptedOnboardingAnnex(ctx, annex, owner, id, fence)
		},
		ActivatePoint: func(ctx context.Context, in merchantparticipationuc.AutoActivatePointInput) (merchantparticipationuc.AutoActivatePointOutput, error) {
			in.ApplicationFence = fence
			return a.ResumeAcceptedMerchantPoint(ctx, in, scope.Owner, scope.Master)
		},
		RecordOutcome: func(ctx context.Context, attempt uuid.UUID, id model.MerchantOnboardingDraftID, stage string, cause error) error {
			return drafts.RecordContinuationOutcome(ctx, review, attempt, id, stage, cause, scope.Owner, scope.Master, fence)
		},
	}

	return reader.ResumeAfterConsent(
		ctx,
		sources,
		scope.Owner,
		scope.Draft,
		scope.Master,
		scope.Attempt,
	)
}
