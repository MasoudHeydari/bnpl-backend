package merchantparticipationuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

func TestOnboardingRunChecksAuthorityBeforeExecutingStages(t *testing.T) {
	t.Parallel()
	owner := model.ExternalMerchantID{1}
	draft := model.MerchantOnboardingDraftID{2}
	profile := model.MerchantProfileID{3}
	master := model.AgreementID{4}
	actor := model.SubjectID{5}
	tenant := model.TenantID{6}
	contextID := model.ContextID{7}
	facts := repo.OnboardingWizardSnapshot{
		Draft:   &repo.OnboardingWizardDraft{ID: draft, Channel: "social", Revision: 1, Sealed: true},
		Profile: &repo.OnboardingWizardProfile{ID: profile, Status: model.PendingReviewMerchantStatus, CommercialStatus: model.ActiveMerchantCommercialStatus},
		Master:  &repo.OnboardingWizardDocument{ID: master, Digest: "issued", Status: model.PendingAcceptanceAgreementStatus},
	}
	pool, conn := mock.NewPool(t), mock.NewConn(t)
	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		}).Times(4)
	reader, err := NewOnboardingWizardReader(
		pool, adapterclock.NewFixed(time.Unix(100, 0), time.UTC),
		func(ctx context.Context, conn repo.Conn, id model.ExternalMerchantID, _ time.Time, requested model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error) {
			require.Equal(t, owner, id)
			require.Equal(t, draft, requested)
			return facts, nil
		},
	)
	require.NoError(t, err)
	sources := OnboardingAdvanceSources{
		SelectPlans: func(context.Context, model.MerchantOnboardingDraftID, uuid.UUID, []model.FinancingPlanVersionID) (OnboardingPlanSelectionOutput, error) {
			t.Fatal("unaccepted or mismatched master cannot select a plan")
			return OnboardingPlanSelectionOutput{}, nil
		},
		EnsureMaster: func(context.Context, agreementuc.EnsureOnboardingMasterInput) (agreementuc.Output, error) {
			t.Fatal("already issued Master cannot be replaced")
			return agreementuc.Output{}, nil
		},
		ActivateMaster: func(context.Context, model.ExternalMerchantID, model.AgreementID) (agreementuc.Output, error) {
			t.Fatal("unaccepted or mismatched master cannot activate")
			return agreementuc.Output{}, nil
		},
		BindPoint: func(context.Context, model.MerchantOnboardingDraftID, int64) (model.MerchantAcceptancePoint, error) {
			t.Fatal("unaccepted or mismatched master cannot bind a Point")
			return model.MerchantAcceptancePoint{}, nil
		},
		EnsureAnnex: func(context.Context, agreementuc.EnsureOnboardingAnnexInput) (agreementuc.Output, error) {
			t.Fatal("unaccepted or mismatched master cannot issue annex")
			return agreementuc.Output{}, nil
		},
		ActivateAnnex: func(context.Context, model.ExternalMerchantID, model.AgreementID) (agreementuc.Output, error) {
			t.Fatal("unaccepted or mismatched master cannot activate annex")
			return agreementuc.Output{}, nil
		},
		ActivatePoint: func(context.Context, AutoActivatePointInput) (AutoActivatePointOutput, error) {
			t.Fatal("unaccepted or mismatched master cannot activate Point")
			return AutoActivatePointOutput{}, nil
		},
		RecordOutcome: func(context.Context, uuid.UUID, model.MerchantOnboardingDraftID, string, error) error {
			t.Fatal("waiting is not a financial or review outcome")
			return nil
		},
	}
	auth := permission.AuthContext{
		SubjectID: actor, TenantID: tenant, ContextID: contextID,
		Permissions: []string{permission.MerchantParticipationsReadMerchant.Code, permission.MerchantParticipationsSubmitMerchant.Code},
	}
	// An unauthenticated caller cannot enter the HTTP path or even read facts.
	_, err = reader.AdvanceApplication(t.Context(), sources, draft)
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized), "%v", err)
	merchantCtx := permission.WithMerchantWorkspace(permission.WithAuthContext(t.Context(), auth), permission.MerchantWorkspace{
		MerchantID: owner, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	out, err := reader.AdvanceApplication(merchantCtx, sources, draft)
	require.NoError(t, err)
	require.Equal(t, "master_consent", out.WaitingFor)
	require.Nil(t, out.Wizard.Master, "HTTP projection must preserve agreement read permission")
	consent := model.MerchantOnboardingConsent{
		CommandID: uuid.New(), Actor: actor, Tenant: tenant, Context: contextID,
		MerchantProfileID: profile,
		Agreement:         model.PointOfferAgreementFreeze{ID: model.AgreementID{9}},
	}
	wait, err := reader.ResumeAfterConsent(
		t.Context(),
		sources,
		owner,
		draft,
		consent,
		uuid.New(),
	)
	require.NoError(t, err)
	require.Equal(t, "new_master_consent", wait)
	consent.Agreement.ID = master
	facts.Review = &model.OnboardingApplicationReview{Status: model.RejectedOnboardingReviewStatus}
	wait, err = reader.ResumeAfterConsent(
		t.Context(),
		sources,
		owner,
		draft,
		consent,
		uuid.New(),
	)
	require.NoError(t, err)
	require.Equal(t, "rejected", wait)
}

func TestOnboardingContinuationDispositionAndBackoff(t *testing.T) {
	t.Parallel()
	failure := errors.New("provider unavailable")
	for _, tc := range []struct {
		wait string
		err  error
		want repo.OnboardingContinuationDisposition
	}{
		{"complete", nil, repo.OnboardingContinuationCompleted},
		{"complete", failure, repo.OnboardingContinuationReady},
		{"new_master_consent", nil, repo.OnboardingContinuationStale},
		{"review_required", failure, repo.OnboardingContinuationWaitingReview},
		{"rejected", failure, repo.OnboardingContinuationRejected},
		{"master_consent", nil, repo.OnboardingContinuationWaitingConsent},
		{"annex_consent", nil, repo.OnboardingContinuationWaitingConsent},
		{"plan_selection", nil, repo.OnboardingContinuationWaitingPlanSelection},
		{"no_eligible_plan", nil, repo.OnboardingContinuationWaitingPrerequisites},
		{"prerequisites", nil, repo.OnboardingContinuationWaitingPrerequisites},
		{"unknown", nil, repo.OnboardingContinuationReady},
	} {
		t.Run(tc.wait, func(t *testing.T) {
			require.Equal(t, tc.want, onboardingContinuationDisposition(tc.wait, tc.err))
		})
	}
	require.Equal(t, 10*time.Second, onboardingContinuationBackoff(0))
	require.Equal(t, 10*time.Second, onboardingContinuationBackoff(1))
	require.Equal(t, 20*time.Second, onboardingContinuationBackoff(2))
	require.Equal(t, 5*time.Minute, onboardingContinuationBackoff(100))
}
