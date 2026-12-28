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
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestAdminListOnboardingUsesExactStageAndScannedCursor(t *testing.T) {
	t.Parallel()
	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	now := time.Unix(100, 0).UTC()
	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error { return handler(ctx, conn) }).Times(2)
	reader, err := NewOnboardingWizardReader(pool, adapterclock.NewFixed(now, time.UTC), func(context.Context, repo.Conn, model.ExternalMerchantID, time.Time, model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error) {
		t.Fatal("list must use shared batched snapshot")
		return repo.OnboardingWizardSnapshot{}, nil
	})
	require.NoError(t, err)
	owner := model.ExternalMerchantID{1}
	first := model.MerchantOnboardingDraftID{1}
	second := model.MerchantOnboardingDraftID{2}
	facts := repo.OnboardingWizardSnapshot{
		Draft:   &repo.OnboardingWizardDraft{ID: second, Revision: 2, Channel: "site", Sealed: true},
		Profile: &repo.OnboardingWizardProfile{ID: model.MerchantProfileID{1}, Status: model.PendingReviewMerchantStatus},
		Master:  &repo.OnboardingWizardDocument{ID: model.AgreementID{1}, Status: model.PendingAcceptanceAgreementStatus, Digest: "offered"},
	}
	read := func(_ context.Context, q repo.Conn, filter repo.OnboardingWizardListFilter, page pagination.KeysetRequest, at time.Time) ([]repo.OnboardingWizardListCandidate, error) {
		require.Same(t, conn, q)
		require.Equal(t, now, at)
		require.Equal(t, &owner, filter.MerchantID)
		require.Equal(t, 1, page.Limit)
		if page.AfterID != "" {
			require.Equal(t, first.String(), page.AfterID)
			return []repo.OnboardingWizardListCandidate{{MerchantID: owner, DraftID: second, CreatedAt: now.Add(-time.Second), Snapshot: facts}}, nil
		}
		return []repo.OnboardingWizardListCandidate{
			{MerchantID: owner, DraftID: first, CreatedAt: now, Snapshot: repo.OnboardingWizardSnapshot{Draft: &repo.OnboardingWizardDraft{ID: first, Revision: 1}}},
			{MerchantID: owner, DraftID: second, CreatedAt: now.Add(-time.Second), Snapshot: facts},
		}, nil
	}
	auth := permission.AuthContext{SubjectID: model.SubjectID{1}, TenantID: model.TenantID{1}, ContextID: model.ContextID{1}, Permissions: []string{permission.MerchantParticipationsReadAny.Code}}
	in := AdminListOnboardingInput{MerchantID: &owner, Stage: "master_acceptance", Page: pagination.KeysetRequest{Limit: 1}}
	_, err = reader.AdminListApplications(t.Context(), permission.AuthContext{}, in, read)
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized), "%v", err)
	noGrant := auth
	noGrant.Permissions = []string{permission.MerchantParticipationsReadMerchant.Code}
	_, err = reader.AdminListApplications(t.Context(), noGrant, in, read)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	out, err := reader.AdminListApplications(t.Context(), auth, in, read)
	require.NoError(t, err)
	require.Empty(t, out.Applications)
	require.True(t, out.Keyset.HasNext)
	require.Equal(t, first.String(), *out.Keyset.NextAfterID)
	in.Page.AfterID = *out.Keyset.NextAfterID
	in.Page.AfterCreatedAt = *out.Keyset.NextAfterCreatedAt
	out, err = reader.AdminListApplications(t.Context(), auth, in, read)
	require.NoError(t, err)
	require.False(t, out.Keyset.HasNext)
	require.Len(t, out.Applications, 1)
	require.Equal(t, second, out.Applications[0].DraftID)
	require.Equal(t, "submitted", out.Applications[0].Status)
	require.Nil(t, out.Applications[0].Wizard.Master)
	require.Equal(t, "restricted", out.Applications[0].Wizard.AgreementDocumentsAccess)
	require.Empty(t, out.Applications[0].Wizard.NextActions)
}
