package agreementuc

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestEnsureOnboardingMasterIssuesWithoutAdminOrConsentAndReusesAcrossPoints(t *testing.T) {
	h, _, drafts, writer, input, draft := masterGenerationFixture(t)
	access, err := NewMerchantAccess(h.uc, fakePool{}, h.uc.merchantProfiles)
	require.NoError(t, err)
	auth := permission.AuthContext{
		SubjectID: model.SubjectID{11}, TenantID: model.TenantID{12}, ContextID: model.ContextID{13},
		Permissions: []string{permission.MerchantParticipationsSubmitMerchant.Code},
	}
	base := permission.WithAuthContext(context.Background(), auth)
	ctx := permission.WithMerchantWorkspace(base, permission.MerchantWorkspace{
		MerchantID: input.MerchantID, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	arg := EnsureOnboardingMasterInput{MerchantID: input.MerchantID, DraftID: draft.ID, DraftRevision: draft.Revision}
	_, err = access.EnsureOnboardingMaster(base, drafts, arg)
	requireCode(t, err, cerr.CodeForbidden)

	foreign := arg
	foreign.MerchantID = model.ExternalMerchantID{99}
	_, err = access.EnsureOnboardingMaster(ctx, drafts, foreign)
	requireCode(t, err, cerr.CodeForbidden)

	reader := mock.NewMerchantOnboardingDraftReader(t)
	drafts.EXPECT().Conn(fakeConn{}).Return(reader).Twice()
	reader.EXPECT().GetByID(ctx, input.MerchantID, draft.ID).Return(draft, nil).Once()
	drafts.EXPECT().Tx(fakeTx{}).Return(writer).Once()
	writer.EXPECT().GetByID(ctx, input.MerchantID, draft.ID).Return(draft, nil).Once()

	issued, err := access.EnsureOnboardingMaster(ctx, drafts, arg)
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, issued.Agreement.Status)
	require.Equal(t, auth.SubjectID, issued.Agreement.CreatedBy)
	require.Nil(t, issued.Agreement.GoverningSince)
	require.Nil(t, issued.Acceptance)
	require.Nil(t, issued.Decision)
	require.Empty(t, h.agreements.masterConsents)
	require.Len(t, h.renderer.calls, 1)

	second := draft
	second.ID = model.MerchantOnboardingDraftID{2}
	snapshot := *draft.Submission
	snapshot.DraftID = second.ID
	channel := *draft.Selection
	channel.ID, channel.DestinationRevision = "second-point", "second-destination"
	snapshot.Channel = channel
	second.Submission, second.Selection = &snapshot, &channel
	reader.EXPECT().GetByID(ctx, input.MerchantID, second.ID).Return(second, nil).Once()
	arg.DraftID = second.ID
	reused, err := access.EnsureOnboardingMaster(ctx, drafts, arg)
	require.NoError(t, err)
	require.True(t, reused.Replayed)
	require.Equal(t, issued.Agreement.ID, reused.Agreement.ID)
	require.Equal(t, issued.Agreement.DocumentSHA256, reused.Agreement.DocumentSHA256)
	require.Len(t, h.agreements.agreements, 1)
	require.Len(t, h.renderer.calls, 1)
	require.Empty(t, h.agreements.masterConsents)
}

func TestEnsureOnboardingMasterResumesOriginalReservationAfterRendererFailure(t *testing.T) {
	h, _, drafts, writer, input, draft := masterGenerationFixture(t)
	access, err := NewMerchantAccess(h.uc, fakePool{}, h.uc.merchantProfiles)
	require.NoError(t, err)
	auth := permission.AuthContext{
		SubjectID: model.SubjectID{11}, TenantID: model.TenantID{12}, ContextID: model.ContextID{13},
		Permissions: []string{permission.MerchantParticipationsSubmitMerchant.Code},
	}
	ctx := permission.WithMerchantWorkspace(permission.WithAuthContext(context.Background(), auth), permission.MerchantWorkspace{
		MerchantID: input.MerchantID, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	arg := EnsureOnboardingMasterInput{MerchantID: input.MerchantID, DraftID: draft.ID, DraftRevision: draft.Revision}
	reader := mock.NewMerchantOnboardingDraftReader(t)
	drafts.EXPECT().Conn(fakeConn{}).Return(reader).Twice()
	reader.EXPECT().GetByID(ctx, input.MerchantID, draft.ID).Return(draft, nil).Twice()
	drafts.EXPECT().Tx(fakeTx{}).Return(writer).Once()
	writer.EXPECT().GetByID(ctx, input.MerchantID, draft.ID).Return(draft, nil).Once()

	h.renderer.err = errors.New("synthetic renderer outage")
	_, err = access.EnsureOnboardingMaster(ctx, drafts, arg)
	require.Error(t, err)
	require.Len(t, h.agreements.agreements, 1)
	var reserved model.AgreementID
	for id, agreement := range h.agreements.agreements {
		reserved = id
		require.Equal(t, model.DraftAgreementStatus, agreement.Status)
		require.Empty(t, agreement.DocumentSHA256)
	}

	h.renderer.err = nil
	out, err := access.EnsureOnboardingMaster(ctx, drafts, arg)
	require.NoError(t, err)
	require.Equal(t, reserved, out.Agreement.ID)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, out.Agreement.Status)
	require.Len(t, h.agreements.agreements, 1)
	require.Empty(t, h.agreements.masterConsents)
}
