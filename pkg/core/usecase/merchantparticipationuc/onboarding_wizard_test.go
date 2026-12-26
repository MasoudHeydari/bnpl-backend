package merchantparticipationuc

import (
	"context"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestOnboardingWizardOnlyReadsTrustedWorkspace(t *testing.T) {
	t.Parallel()
	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	owner := model.ExternalMerchantID{1}
	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		}).Once()
	r, err := NewOnboardingWizardReader(
		pool, adapterclock.NewFixed(time.Unix(100, 0), time.UTC),
		func(_ context.Context, q repo.Conn, scoped model.ExternalMerchantID, at time.Time) (repo.OnboardingWizardSnapshot, error) {
			require.Same(t, conn, q)
			require.Equal(t, owner, scoped)
			require.Equal(t, time.Unix(100, 0).UTC(), at)
			return repo.OnboardingWizardSnapshot{}, nil
		},
	)
	require.NoError(t, err)
	auth := permission.AuthContext{
		SubjectID: model.SubjectID{2}, Permissions: []string{permission.MerchantParticipationsReadMerchant.Code},
	}
	ctx := permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{
		MerchantID: owner, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	limited := permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{
		MerchantID: owner, Scope: model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets},
	})

	_, err = r.Get(t.Context(), auth)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	_, err = r.Get(limited, auth)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	withoutGrant := auth
	withoutGrant.Permissions = nil
	_, err = r.Get(ctx, withoutGrant)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	_, err = r.Get(ctx, permission.AuthContext{})
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized), "%v", err)

	out, err := r.Get(ctx, auth)
	require.NoError(t, err)
	require.Equal(t, "open_draft", out.CurrentStage)
	require.Equal(t, []string{"open_draft"}, out.NextActions)
	require.NotNil(t, out.Points)
	require.NotNil(t, out.CompletedStages)
	require.False(t, out.CanIssuePaymentLink)
}

func TestOnboardingWizardProjectsExactCurrentPointAndDocument(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	governing := now.Add(-time.Hour)
	masterID := model.AgreementID{1}
	planVersion := model.FinancingPlanVersionID{2}
	facts := repo.OnboardingWizardSnapshot{
		Draft: &repo.OnboardingWizardDraft{ID: model.MerchantOnboardingDraftID{1}, Revision: 2, Channel: "social", Sealed: true},
		Profile: &repo.OnboardingWizardProfile{
			ID: model.MerchantProfileID{1}, Status: model.PendingReviewMerchantStatus,
			CommercialStatus: model.ActiveMerchantCommercialStatus,
		},
		Master: &repo.OnboardingWizardDocument{
			ID: masterID, Digest: "current-master", Status: model.PendingAcceptanceAgreementStatus,
		},
		Points: []repo.OnboardingWizardPoint{
			{
				ID: model.MerchantAcceptancePointID{1}, Selected: true, Status: model.PendingReadinessAcceptancePointStatus,
				Eligibility: []repo.OnboardingWizardEligibility{{PlanVersionID: planVersion, Current: true, Status: model.ApprovedEligibilityStatus, Revision: 2}},
				Annexes: []repo.OnboardingWizardDocument{
					{ID: model.AgreementID{3}, Digest: "old-annex", Status: model.PendingAcceptanceAgreementStatus,
						MasterID: &masterID, PlanVersionID: &planVersion, ApprovalRevision: 1},
				},
			},
		},
	}
	out := projectOnboardingWizard(facts, now)
	require.Equal(t, "master_acceptance", out.CurrentStage)
	require.Equal(t, []string{"review_master_for_acceptance"}, out.NextActions)
	require.Equal(t, facts.Points[0].Annexes[0].ID, out.Points[0].Annexes[0].ID)

	facts.Master.Acknowledged = true
	out = projectOnboardingWizard(facts, now)
	require.Equal(t, "master_activation_pending", out.CurrentStage)
	require.Empty(t, out.NextActions)

	facts.Master.Status = model.ActiveAgreementStatus
	facts.Master.GoverningSince = &governing
	out = projectOnboardingWizard(facts, now)
	require.Equal(t, "annex_issuance_pending", out.CurrentStage, "old approval revision is not valid for this point")
	require.Equal(t, "unconfirmed", out.Readiness.CommercialTerms)

	doc := &facts.Points[0].Annexes[0]
	doc.ApprovalRevision = 2
	out = projectOnboardingWizard(facts, now)
	require.Equal(t, "annex_acceptance", out.CurrentStage)
	require.Equal(t, "snapshot_available", out.Readiness.CommercialTerms)

	doc.Acknowledged = true
	doc.Status = model.ActiveAgreementStatus
	doc.GoverningSince = &governing
	out = projectOnboardingWizard(facts, now)
	require.Equal(t, "point_activation_pending", out.CurrentStage)
	require.Equal(t, []string{"activate_point"}, out.NextActions)
	require.False(t, out.CanIssuePaymentLink)
	require.False(t, out.Readiness.OperationalReady)
	require.Equal(t, "unknown", out.Readiness.SettlementReadiness)
	require.Contains(t, out.Blockers, StatusBlocker{Code: "POINT_SETTLEMENT_READINESS_UNCONFIRMED"})

	facts.Points[0].Status = model.ActiveAcceptancePointStatus
	out = projectOnboardingWizard(facts, now)
	require.Equal(t, "payment_link_pending", out.CurrentStage)
	require.Contains(t, out.CompletedStages, "point_activated")
	require.Contains(t, out.Blockers, StatusBlocker{Code: "POINT_ORIGINATION_NOT_ENABLED"})
	require.Equal(t, model.PendingReviewMerchantStatus, out.Profile.Status)
	require.False(t, out.CanIssuePaymentLink)
	require.False(t, out.CanIssuePreviewPaymentLink)
	require.False(t, out.PurchaseAvailable)
	require.False(t, out.NewCommitmentAllowed)
	require.False(t, out.Readiness.OperationalReady)
}

func TestWizardStatusDoesNotExposeDocumentsWithoutSeparateReadGrant(t *testing.T) {
	t.Parallel()
	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	owner := model.ExternalMerchantID{1}
	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		}).Times(3)
	facts := repo.OnboardingWizardSnapshot{
		Draft:   &repo.OnboardingWizardDraft{ID: model.MerchantOnboardingDraftID{1}, Revision: 2, Channel: "social", Sealed: true},
		Profile: &repo.OnboardingWizardProfile{ID: model.MerchantProfileID{1}, Status: model.PendingReviewMerchantStatus},
		Master: &repo.OnboardingWizardDocument{
			ID: model.AgreementID{1}, Digest: "offered", Status: model.PendingAcceptanceAgreementStatus,
		},
		Points: []repo.OnboardingWizardPoint{
			{
				ID: model.MerchantAcceptancePointID{1},
				Annexes: []repo.OnboardingWizardDocument{
					{ID: model.AgreementID{2}, Status: model.DraftAgreementStatus, Digest: "unoffered"},
					{ID: model.AgreementID{3}, Status: model.PendingAcceptanceAgreementStatus, Digest: "offered"},
				},
			},
		},
	}
	r, err := NewOnboardingWizardReader(
		pool, adapterclock.NewFixed(time.Unix(100, 0), time.UTC),
		func(_ context.Context, _ repo.Conn, _ model.ExternalMerchantID, _ time.Time) (repo.OnboardingWizardSnapshot, error) {
			return facts, nil
		},
	)
	require.NoError(t, err)
	auth := permission.AuthContext{
		SubjectID: model.SubjectID{2}, Permissions: []string{permission.MerchantParticipationsReadMerchant.Code},
	}
	ctx := permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{
		MerchantID: owner, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})

	out, err := r.Get(ctx, auth)
	require.NoError(t, err)
	require.Equal(t, "master_acceptance", out.CurrentStage)
	require.Nil(t, out.Master)
	require.Equal(t, "restricted", out.AgreementDocumentsAccess)
	require.Empty(t, out.Points[0].Annexes)
	require.Empty(t, out.NextActions)
	require.Contains(t, out.Blockers, StatusBlocker{Code: "AGREEMENT_READ_PERMISSION_REQUIRED"})

	auth.Permissions = append(auth.Permissions, permission.AgreementsReadMerchant.Code)
	out, err = r.Get(ctx, auth)
	require.NoError(t, err)
	require.NotNil(t, out.Master)
	require.Equal(t, "available", out.AgreementDocumentsAccess)
	require.Len(t, out.Points[0].Annexes, 1)
	require.Equal(t, model.AgreementID{3}, out.Points[0].Annexes[0].ID)
	require.Equal(t, []string{"review_master_for_acceptance"}, out.NextActions)

	facts.Master.Status = model.DraftAgreementStatus
	out, err = r.Get(ctx, auth)
	require.NoError(t, err)
	require.Nil(t, out.Master)
	require.Equal(t, "master_issuance_pending", out.CurrentStage)
}

func TestOnboardingWizardPreviewCapabilityUsesIssuancePolicy(t *testing.T) {
	t.Parallel()

	now := time.Unix(1000, 0)
	governing := now.Add(-time.Hour)
	masterID := model.AgreementID{1}
	planVersion := model.FinancingPlanVersionID{2}
	pointID := model.MerchantAcceptancePointID{1}
	facts := repo.OnboardingWizardSnapshot{
		Draft: &repo.OnboardingWizardDraft{ID: model.MerchantOnboardingDraftID{1}, Revision: 2, Channel: "social", Sealed: true},
		Profile: &repo.OnboardingWizardProfile{
			ID: model.MerchantProfileID{1}, Status: model.PendingReviewMerchantStatus,
			CommercialStatus: model.ActiveMerchantCommercialStatus,
		},
		Master: &repo.OnboardingWizardDocument{
			ID: masterID, Digest: "current-master", Status: model.ActiveAgreementStatus,
			Acknowledged: true, GoverningSince: &governing,
		},
		Points: []repo.OnboardingWizardPoint{
			{
				ID: pointID, Selected: true, Status: model.ActiveAcceptancePointStatus, LifecycleRevision: 4,
				Eligibility: []repo.OnboardingWizardEligibility{{PlanVersionID: planVersion, Current: true, Status: model.ApprovedEligibilityStatus, Revision: 2}},
				Annexes: []repo.OnboardingWizardDocument{{
					ID: model.AgreementID{3}, Digest: "annex", Status: model.ActiveAgreementStatus, Acknowledged: true,
					GoverningSince: &governing, MasterID: &masterID, PlanVersionID: &planVersion, ApprovalRevision: 2,
				}},
			},
			{ID: model.MerchantAcceptancePointID{9}, Selected: false, Status: model.PendingReadinessAcceptancePointStatus, LifecycleRevision: 1},
		},
	}

	newReader := func(preview func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64) error) *OnboardingWizardReader {
		pool := mock.NewPool(t)
		conn := mock.NewConn(t)
		pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
			RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
				return handler(ctx, conn)
			}).Once()
		r, err := NewOnboardingWizardReader(
			pool, adapterclock.NewFixed(now, time.UTC),
			func(context.Context, repo.Conn, model.ExternalMerchantID, time.Time) (repo.OnboardingWizardSnapshot, error) {
				return facts, nil
			},
		)
		require.NoError(t, err)
		r.UsePreviewIssuanceEvaluator(preview)
		return r
	}

	auth := permission.AuthContext{
		SubjectID: model.SubjectID{2}, Permissions: []string{
			permission.MerchantParticipationsReadMerchant.Code, permission.AgreementsReadMerchant.Code,
			permission.MerchantPaymentLinksManageMerchant.Code,
		},
	}
	ctx := permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{
		MerchantID: model.ExternalMerchantID{1}, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})

	available := newReader(func(_ context.Context, _ permission.AuthContext, id model.MerchantAcceptancePointID, revision int64) error {
		require.Equal(t, pointID, id)
		require.EqualValues(t, 4, revision)
		return nil
	})
	out, err := available.Get(ctx, auth)
	require.NoError(t, err)
	require.Equal(t, "payment_link_pending", out.CurrentStage)
	require.True(t, out.CanIssuePreviewPaymentLink)
	require.False(t, out.CanIssuePaymentLink)
	require.False(t, out.PurchaseAvailable)
	require.False(t, out.NewCommitmentAllowed)
	require.Equal(t, []string{"issue_preview_payment_link"}, out.NextActions)

	blocked := newReader(func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64) error {
		return cerr.Conflict(nil)
	})
	out, err = blocked.Get(ctx, auth)
	require.NoError(t, err)
	require.False(t, out.CanIssuePreviewPaymentLink)
	require.Contains(t, out.Blockers, StatusBlocker{Code: "PREVIEW_PAYMENT_LINK_UNAVAILABLE"})
	require.False(t, out.NewCommitmentAllowed)

	facts.Points[0].Status = model.SuspendedAcceptancePointStatus
	suspended := newReader(func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64) error {
		t.Fatal("suspended points must not evaluate preview issuance")
		return nil
	})
	out, err = suspended.Get(ctx, auth)
	require.NoError(t, err)
	require.False(t, out.CanIssuePreviewPaymentLink)
	require.False(t, out.NewCommitmentAllowed)
}
