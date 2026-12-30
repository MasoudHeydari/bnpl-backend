package merchantparticipationuc

import (
	"context"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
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
		func(_ context.Context, q repo.Conn, scoped model.ExternalMerchantID, at time.Time, id model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error) {
			require.Same(t, conn, q)
			require.Equal(t, owner, scoped)
			require.Equal(t, time.Unix(100, 0).UTC(), at)
			require.True(t, id.IsZero())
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

	_, err = r.Get(t.Context(), auth, model.MerchantOnboardingDraftID{})
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	_, err = r.Get(limited, auth, model.MerchantOnboardingDraftID{})
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	withoutGrant := auth
	withoutGrant.Permissions = nil
	_, err = r.Get(ctx, withoutGrant, model.MerchantOnboardingDraftID{})
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	_, err = r.Get(ctx, permission.AuthContext{}, model.MerchantOnboardingDraftID{})
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized), "%v", err)

	out, err := r.Get(ctx, auth, model.MerchantOnboardingDraftID{})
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

	facts.Master.CorporateSigningRequired = true
	out = projectOnboardingWizard(facts, now)
	require.Equal(t, "master_acceptance", out.CurrentStage)
	require.Contains(t, out.Blockers, StatusBlocker{Code: "MERCHANT_SIGNING_AUTHORITY_REQUIRED"})
	require.Empty(t, out.NextActions)
	require.False(t, out.OnboardingComplete)
	facts.Master.CorporateSigningRequired = false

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
	require.Equal(t, "onboarding_complete", out.CurrentStage)
	require.Contains(t, out.CompletedStages, "point_activated")
	require.NotContains(t, out.Blockers, StatusBlocker{Code: "POINT_PAYMENT_LINK_REQUIRED"})
	require.True(t, out.OnboardingComplete)
	require.NotContains(t, out.CompletedStages, "payment_link_published")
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
		func(_ context.Context, _ repo.Conn, _ model.ExternalMerchantID, _ time.Time, _ model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error) {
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

	out, err := r.Get(ctx, auth, model.MerchantOnboardingDraftID{})
	require.NoError(t, err)
	require.Equal(t, "master_acceptance", out.CurrentStage)
	require.Nil(t, out.Master)
	require.Equal(t, "restricted", out.AgreementDocumentsAccess)
	require.Empty(t, out.Points[0].Annexes)
	require.Empty(t, out.NextActions)
	require.Contains(t, out.Blockers, StatusBlocker{Code: "AGREEMENT_READ_PERMISSION_REQUIRED"})

	auth.Permissions = append(auth.Permissions, permission.AgreementsReadMerchant.Code)
	out, err = r.Get(ctx, auth, model.MerchantOnboardingDraftID{})
	require.NoError(t, err)
	require.NotNil(t, out.Master)
	require.Equal(t, "available", out.AgreementDocumentsAccess)
	require.Len(t, out.Points[0].Annexes, 1)
	require.Equal(t, model.AgreementID{3}, out.Points[0].Annexes[0].ID)
	require.Equal(t, []string{"review_master_for_acceptance"}, out.NextActions)

	facts.Master.Status = model.DraftAgreementStatus
	out, err = r.Get(ctx, auth, model.MerchantOnboardingDraftID{})
	require.NoError(t, err)
	require.Nil(t, out.Master)
	require.Equal(t, "master_issuance_pending", out.CurrentStage)
}

func TestOnboardingWizardPublicationCapabilityUsesIssuancePolicy(t *testing.T) {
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
				PaymentLinks: repo.OnboardingWizardPaymentLinks{PreparedCount: 1},
				Eligibility:  []repo.OnboardingWizardEligibility{{PlanID: model.FinancingPlanID{1}, PlanVersionID: planVersion, Current: true, Status: model.ApprovedEligibilityStatus, Revision: 2}},
				Annexes: []repo.OnboardingWizardDocument{{
					ID: model.AgreementID{3}, Digest: "annex", Status: model.ActiveAgreementStatus, Acknowledged: true,
					GoverningSince: &governing, MasterID: &masterID, PlanVersionID: &planVersion, ApprovalRevision: 2,
				}},
			},
			{ID: model.MerchantAcceptancePointID{9}, Selected: false, Status: model.PendingReadinessAcceptancePointStatus, LifecycleRevision: 1},
		},
	}

	newReader := func(preview func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64, model.PointActivationPlanSelection) error) *OnboardingWizardReader {
		pool := mock.NewPool(t)
		conn := mock.NewConn(t)
		pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
			RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
				return handler(ctx, conn)
			}).Once()
		r, err := NewOnboardingWizardReader(
			pool, adapterclock.NewFixed(now, time.UTC),
			func(context.Context, repo.Conn, model.ExternalMerchantID, time.Time, model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error) {
				return facts, nil
			},
		)
		require.NoError(t, err)
		r.UsePublicationEvaluator(func(ctx context.Context, auth permission.AuthContext, point model.MerchantAcceptancePointID, revision int64, plans []model.PointActivationPlanSelection) ([]error, error) {
			results := make([]error, len(plans))
			for i, choice := range plans {
				results[i] = preview(ctx, auth, point, revision, choice)
			}
			return results, nil
		})
		return r
	}

	auth := permission.AuthContext{
		SubjectID: model.SubjectID{2}, TenantID: model.TenantID{3}, ContextID: model.ContextID{4}, Permissions: []string{
			permission.MerchantParticipationsReadMerchant.Code, permission.AgreementsReadMerchant.Code,
			permission.MerchantPaymentLinksManageMerchant.Code,
		},
	}
	ctx := permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{
		MerchantID: model.ExternalMerchantID{1}, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})

	available := newReader(func(_ context.Context, _ permission.AuthContext, id model.MerchantAcceptancePointID, revision int64, selection model.PointActivationPlanSelection) error {
		require.Equal(t, pointID, id)
		require.EqualValues(t, 4, revision)
		require.Equal(t, model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{1}, PlanVersionID: planVersion}, selection)
		return nil
	})
	out, err := available.Get(ctx, auth, model.MerchantOnboardingDraftID{})
	require.NoError(t, err)
	require.Equal(t, "onboarding_complete", out.CurrentStage)
	require.True(t, out.OnboardingComplete, "Point activation completes onboarding without publication")
	require.NotContains(t, out.CompletedStages, "payment_link_published")
	require.EqualValues(t, 1, out.Points[0].PaymentLinks.PreparedCount)
	require.False(t, out.CanIssuePreviewPaymentLink)
	require.True(t, out.CanIssuePaymentLink, "the issuance evaluator creates a published link, not an internal preview")
	require.False(t, out.PurchaseAvailable)
	require.False(t, out.NewCommitmentAllowed)
	require.Equal(t, []string{"issue_payment_link"}, out.NextActions)

	blocked := newReader(func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64, model.PointActivationPlanSelection) error {
		return cerr.Conflict(nil)
	})
	out, err = blocked.Get(ctx, auth, model.MerchantOnboardingDraftID{})
	require.NoError(t, err)
	require.False(t, out.CanIssuePreviewPaymentLink)
	require.Contains(t, out.Blockers, StatusBlocker{Code: "POINT_PUBLICATION_READINESS_UNCONFIRMED"})
	require.False(t, out.NewCommitmentAllowed)

	pinned := model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID{1}, Version: 2, ObservedAt: now.Add(-time.Minute)}
	facts.Points[0].EverActivated = true
	facts.Points[0].Destination = &pinned
	facts.Points[0].PaymentLinks = repo.OnboardingWizardPaymentLinks{PreparedCount: 1, PublishedCount: 2, ValidPublishedCount: 1, UsablePublishedCount: 1}
	facts.Points[1].PaymentLinks = repo.OnboardingWizardPaymentLinks{PreparedCount: 3}
	facts.Points[1].Destination = &model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID{9}, Version: 9, ObservedAt: now}
	for _, tc := range []struct {
		name  string
		read  func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error)
		state string
		ready bool
	}{
		{name: "configured and ready", read: func(_ context.Context, owner model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
			require.Equal(t, model.ExternalMerchantID{1}, owner)
			return model.SettlementDestinationReference{ID: pinned.ID, Version: pinned.Version, ObservedAt: now}, nil
		}, state: "ready", ready: true},
		{name: "disabled provider", state: "not_configured"},
		{name: "temporary FC outage", read: func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
			return model.SettlementDestinationReference{}, cerr.ServiceUnavailable(nil)
		}, state: "unknown"},
		{name: "no verified destination", read: func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
			return model.SettlementDestinationReference{}, cerr.Conflict(extcheckoutpayment.ErrSettlementDestinationNotReady)
		}, state: "not_ready"},
		{name: "FC RPC conflict is not authoritative not_ready", read: func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
			return model.SettlementDestinationReference{}, cerr.Conflict(extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, nil))
		}, state: "unknown"},
		{name: "changed version", read: func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
			return model.SettlementDestinationReference{ID: pinned.ID, Version: 3, ObservedAt: now}, nil
		}, state: "destination_changed"},
		{name: "stale observation", read: func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
			return model.SettlementDestinationReference{ID: pinned.ID, Version: pinned.Version, ObservedAt: pinned.ObservedAt.Add(-time.Second)}, nil
		}, state: "unknown"},
		{name: "future observation", read: func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
			return model.SettlementDestinationReference{ID: pinned.ID, Version: pinned.Version, ObservedAt: now.Add(time.Second)}, nil
		}, state: "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newReader(func(_ context.Context, _ permission.AuthContext, id model.MerchantAcceptancePointID, revision int64, selection model.PointActivationPlanSelection) error {
				require.Equal(t, pointID, id)
				require.EqualValues(t, 4, revision)
				return nil
			})
			r.UseSettlementReadinessEvaluator(tc.read)
			state, err := r.Get(ctx, auth, model.MerchantOnboardingDraftID{})
			require.NoError(t, err)
			require.True(t, state.OnboardingComplete)
			require.Equal(t, "onboarding_complete", state.CurrentStage)
			require.Contains(t, state.CompletedStages, "payment_link_published")
			require.True(t, state.Points[0].OnboardingComplete)
			require.False(t, state.Points[1].OnboardingComplete)
			require.EqualValues(t, 0, state.Points[1].PaymentLinks.UsablePublishedCount)
			require.True(t, state.CanIssuePaymentLink)
			require.False(t, state.CanIssuePreviewPaymentLink)
			require.Equal(t, tc.state, state.Readiness.SettlementReadiness)
			require.Equal(t, tc.ready, state.Readiness.OperationalReady)
			require.Equal(t, tc.ready, state.PurchaseAvailable)
			require.Equal(t, tc.ready, state.NewCommitmentAllowed)
		})
	}

	commercialOutage := newReader(func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64, model.PointActivationPlanSelection) error {
		return cerr.ExternalServiceUnavailable(nil)
	})
	commercialOutage.UseSettlementReadinessEvaluator(func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
		t.Fatal("an unconfirmed commercial publication must not query FC")
		return model.SettlementDestinationReference{}, nil
	})
	out, err = commercialOutage.Get(ctx, auth, model.MerchantOnboardingDraftID{})
	require.NoError(t, err)
	require.Equal(t, "onboarding_complete", out.CurrentStage)
	require.True(t, out.OnboardingComplete)
	require.Equal(t, "unknown", out.Readiness.PublicationCommercial)
	require.False(t, out.CanIssuePaymentLink)
	require.False(t, out.PurchaseAvailable)
	require.Contains(t, out.CompletedStages, "payment_link_published")

	readOnly := auth
	readOnly.Permissions = []string{permission.MerchantParticipationsReadMerchant.Code}
	r := newReader(func(_ context.Context, _ permission.AuthContext, id model.MerchantAcceptancePointID, revision int64, selection model.PointActivationPlanSelection) error {
		require.Equal(t, pointID, id)
		require.EqualValues(t, 4, revision)
		require.Equal(t, model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{1}, PlanVersionID: planVersion}, selection)
		return nil
	})
	r.UseSettlementReadinessEvaluator(func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
		return model.SettlementDestinationReference{ID: pinned.ID, Version: pinned.Version, ObservedAt: now}, nil
	})
	out, err = r.Get(ctx, readOnly, model.MerchantOnboardingDraftID{})
	require.NoError(t, err)
	require.True(t, out.PurchaseAvailable, "viewing permission does not change the Point's financial readiness")
	require.False(t, out.CanIssuePaymentLink)
	require.Nil(t, out.Master)

	// A temporarily paused plan cannot make an already published link disappear.
	facts.Points[0].PaymentLinks.UsablePublishedCount = 0
	facts.Points[0].Eligibility[0].MerchantPaused = true
	paused := newReader(func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64, model.PointActivationPlanSelection) error {
		return cerr.Conflict(nil)
	})
	out, err = paused.Get(ctx, auth, model.MerchantOnboardingDraftID{})
	require.NoError(t, err)
	require.True(t, out.OnboardingComplete)
	require.False(t, out.PurchaseAvailable)
	require.NotContains(t, out.Blockers, StatusBlocker{Code: "POINT_PAYMENT_LINK_REQUIRED"})
	require.NotContains(t, out.NextActions, "issue_payment_link")
	require.Contains(t, out.Blockers, StatusBlocker{Code: "POINT_NO_ELIGIBLE_PLAN"})
	require.Empty(t, out.PublicationReadyPlans)
	facts.Points[0].Eligibility[0].MerchantPaused = false
	facts.Points[0].PaymentLinks.ValidPublishedCount = 0

	revoked := newReader(func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64, model.PointActivationPlanSelection) error {
		return nil
	})
	revoked.UseSettlementReadinessEvaluator(func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
		t.Fatal("an absent usable publication must not query FC")
		return model.SettlementDestinationReference{}, nil
	})
	out, err = revoked.Get(ctx, auth, model.MerchantOnboardingDraftID{})
	require.NoError(t, err)
	require.Equal(t, "onboarding_complete", out.CurrentStage)
	require.True(t, out.OnboardingComplete)
	require.False(t, out.PurchaseAvailable)
	require.True(t, out.CanIssuePaymentLink)
	require.Equal(t, []string{"issue_payment_link"}, out.NextActions)

	facts.Points[0].Status = model.SuspendedAcceptancePointStatus
	suspended := newReader(func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64, model.PointActivationPlanSelection) error {
		t.Fatal("suspended points must not evaluate preview issuance")
		return nil
	})
	out, err = suspended.Get(ctx, auth, model.MerchantOnboardingDraftID{})
	require.NoError(t, err)
	require.False(t, out.CanIssuePreviewPaymentLink)
	require.False(t, out.NewCommitmentAllowed)
	require.True(t, out.OnboardingComplete)
	require.Contains(t, out.CompletedStages, "point_activated")
	require.Contains(t, out.CompletedStages, "payment_link_published")
}

func TestOnboardingWizardExactApplicationAndOperatorRead(t *testing.T) {
	t.Parallel()
	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	owner, id := model.ExternalMerchantID{1}, model.MerchantOnboardingDraftID{2}
	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		}).Times(3)
	r, err := NewOnboardingWizardReader(
		pool, adapterclock.NewFixed(time.Unix(100, 0), time.UTC),
		func(_ context.Context, _ repo.Conn, scoped model.ExternalMerchantID, _ time.Time, requested model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error) {
			require.Equal(t, owner, scoped)
			if requested != id {
				return repo.OnboardingWizardSnapshot{}, nil
			}

			return repo.OnboardingWizardSnapshot{Draft: &repo.OnboardingWizardDraft{ID: id, Channel: "channel", Sealed: true}}, nil
		},
	)
	require.NoError(t, err)
	auth := permission.AuthContext{
		SubjectID: model.SubjectID{3}, TenantID: model.TenantID{4}, ContextID: model.ContextID{5},
		Permissions: []string{permission.MerchantParticipationsReadMerchant.Code},
	}
	ctx := permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{
		MerchantID: owner, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})

	_, err = r.AdminGetApplication(ctx, auth, owner, id)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	_, err = r.Get(ctx, auth, model.MerchantOnboardingDraftID{9})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
	merchantStatus, err := r.Get(ctx, auth, id)
	require.NoError(t, err)
	require.Equal(t, id, merchantStatus.Draft.ID)
	require.Equal(t, "profile_pending", merchantStatus.CurrentStage)

	admin := auth
	admin.Permissions = []string{permission.MerchantParticipationsReadAny.Code}
	adminStatus, err := r.AdminGetApplication(t.Context(), admin, owner, id)
	require.NoError(t, err)
	require.Equal(t, id, adminStatus.Draft.ID)
	require.Equal(t, merchantStatus.CurrentStage, adminStatus.CurrentStage)
	require.Equal(t, "restricted", adminStatus.AgreementDocumentsAccess)
	require.Empty(t, adminStatus.NextActions)
	require.False(t, adminStatus.NewCommitmentAllowed)
}

func TestOnboardingWizardRequiresEverySelectedPlanAnnex(t *testing.T) {
	now := time.Unix(1000, 0)
	governing := now.Add(-time.Hour)
	masterID := model.AgreementID{1}
	first, second := model.FinancingPlanVersionID{1}, model.FinancingPlanVersionID{2}
	facts := repo.OnboardingWizardSnapshot{
		Draft:   &repo.OnboardingWizardDraft{ID: model.MerchantOnboardingDraftID{1}, Revision: 2, Channel: "social", Sealed: true},
		Profile: &repo.OnboardingWizardProfile{ID: model.MerchantProfileID{1}, Status: model.PendingReviewMerchantStatus},
		Master:  &repo.OnboardingWizardDocument{ID: masterID, Acknowledged: true, Digest: "master", Status: model.ActiveAgreementStatus, GoverningSince: &governing},
		Points: []repo.OnboardingWizardPoint{{
			ID: model.MerchantAcceptancePointID{1}, Selected: true, Status: model.PendingReadinessAcceptancePointStatus,
			Eligibility: []repo.OnboardingWizardEligibility{
				{PlanVersionID: first, Current: true, Status: model.ApprovedEligibilityStatus, Revision: 1},
				{PlanVersionID: second, Current: true, Status: model.ApprovedEligibilityStatus, Revision: 1},
			},
			Annexes: []repo.OnboardingWizardDocument{{
				ID: model.AgreementID{2}, Status: model.ActiveAgreementStatus, Acknowledged: true, Digest: "first", MasterID: &masterID, PlanVersionID: &first, ApprovalRevision: 1, GoverningSince: &governing,
			}},
		}},
	}
	require.Equal(t, "annex_issuance_pending", projectOnboardingWizard(facts, now).CurrentStage)
	facts.Points[0].Annexes = append(facts.Points[0].Annexes, repo.OnboardingWizardDocument{
		ID: model.AgreementID{3}, Status: model.PendingAcceptanceAgreementStatus, Digest: "second", MasterID: &masterID, PlanVersionID: &second, ApprovalRevision: 1,
	})
	require.Equal(t, "annex_acceptance", projectOnboardingWizard(facts, now).CurrentStage)
	facts.Points[0].Annexes[1].Acknowledged = true
	require.Equal(t, "annex_activation_pending", projectOnboardingWizard(facts, now).CurrentStage)
	facts.Points[0].Annexes[1].Status = model.ActiveAgreementStatus
	facts.Points[0].Annexes[1].GoverningSince = &governing
	require.Equal(t, "point_activation_pending", projectOnboardingWizard(facts, now).CurrentStage)

	// Later material changes on an already active Point retain its historical
	// onboarding and the sibling's authority, while only the affected Annex
	// enters a fresh issuance/consent workflow.
	facts.Points[0].Status = model.ActiveAcceptancePointStatus
	facts.Points[0].LifecycleRevision = 1
	facts.Points[0].PaymentLinks.PublishedCount = 1
	facts.Points[0].PaymentLinks.ValidPublishedCount = 1
	facts.Points[0].PaymentLinks.UsablePublishedCount = 1
	facts.Points[0].Eligibility[0].PlanID = model.FinancingPlanID{1}
	facts.Points[0].Eligibility[1].PlanID = model.FinancingPlanID{2}
	valid, invalid := true, false
	facts.Points[0].Annexes[0].TermsCurrent = &valid
	facts.Points[0].Annexes[1].TermsCurrent = &invalid
	status := projectOnboardingWizard(facts, now)
	require.True(t, status.OnboardingComplete)
	require.Equal(t, "annex_issuance_pending", status.CurrentStage)
	calls := 0
	_, err := runOnboardingStage(t.Context(), OnboardingAdvanceSources{EnsureAnnex: func(_ context.Context, in agreementuc.EnsureOnboardingAnnexInput) (agreementuc.Output, error) {
		calls++
		require.Equal(t, second, in.Scope.PlanVersionID)
		return agreementuc.Output{}, nil
	}}, model.ExternalMerchantID{1}, onboardingCommandActor{}, nil, status)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	facts.Points[0].Eligibility[1].TermsAvailable = &invalid
	require.Equal(t, "onboarding_complete", projectOnboardingWizard(facts, now).CurrentStage, "missing policy for a sibling does not block an accepted plan")
}
