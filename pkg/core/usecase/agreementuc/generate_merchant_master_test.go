package agreementuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type masterFixtureProfiles struct{ fakeMerchantLifecycleProfiles }

func (masterFixtureProfiles) Conn(repo.Conn) repo.MerchantProfileConnQueryer {
	return masterFixtureProfileReader{}
}

type masterFixtureProfileReader struct{ fakeMerchantLifecycleProfilesQ }

func (r masterFixtureProfileReader) GetByMerchantID(ctx context.Context, id model.ExternalMerchantID) (model.MerchantProfile, error) {
	if id != fixtureExternalMerchant {
		return model.MerchantProfile{}, notFound()
	}

	profile, err := r.GetByID(ctx, model.MerchantProfileID{1})
	profile.Status = model.PendingReviewMerchantStatus
	return profile, err
}

type masterFixtureSource struct {
	fixtureGenerationSource
	revalidations    int
	failRevalidation int
}

func (s *masterFixtureSource) ResolveParties(ctx context.Context, in GenerateInput) (model.AgreementPartySnapshot, error) {
	in.AgreementType = model.MerchantCooperationAgreementType
	facts, err := s.fixtureGenerationSource.ResolveParties(ctx, in)
	if err != nil {
		return model.AgreementPartySnapshot{}, err
	}

	legal := facts.Counterparty.MerchantLegal
	legal.Kind, legal.NationalCode, legal.NationalIdentifier = "individual", "1000000014", ""
	return facts, nil
}

func (s *masterFixtureSource) RevalidateMerchantLegalEvidence(context.Context, GenerateInput, model.AgreementPartySnapshot) (int64, error) {
	s.revalidations++
	if s.revalidations == s.failRevalidation {
		return 0, cerr.Conflict(errors.New("synthetic legal revision changed"))
	}

	return 1, nil
}

func masterGenerationFixture(t *testing.T) (*harness, context.Context, *mock.MerchantOnboardingDraft, *mock.MerchantOnboardingDraftWriter, GenerateMerchantMasterInput, model.MerchantOnboardingDraft) {
	t.Helper()

	h := newHarness(t)
	h.uc.merchantProfiles = masterFixtureProfiles{}
	h.uc.generationSource = &masterFixtureSource{}
	h.activeTemplate(t, "v1_master", model.MerchantMasterAgreementType, "<html><body>{{.Party.name}}</body></html>")
	ctx := permission.WithAuthContext(context.Background(), permission.AuthContext{
		SubjectID: h.admin, Permissions: []string{permission.AgreementsManageAny.Code},
	})
	input := GenerateMerchantMasterInput{
		CommandID: uuid.New(), MerchantID: fixtureExternalMerchant, DraftID: model.MerchantOnboardingDraftID{1},
		DraftRevision: 2, TemplateCode: "v1_master",
	}
	observed, sealed := h.now.Add(-time.Hour), h.now.Add(-time.Minute)
	channel := model.SalesChannelSnapshot{
		ID: "synthetic-social", ExternalMerchantID: input.MerchantID, Kind: model.SocialMediaSalesChannel,
		Status: model.ActiveSalesChannel, ReferenceVersion: "1", DestinationRevision: "same", ObservedAt: observed,
	}
	draft := model.MerchantOnboardingDraft{
		ID: input.DraftID, ExternalMerchant: input.MerchantID, Revision: input.DraftRevision,
		SealedAt: &sealed, Selection: &channel, Submission: &model.MerchantOnboardingSubmissionSnapshot{
			Schema: model.MerchantOnboardingSubmissionSchema, DraftID: input.DraftID, Merchant: input.MerchantID,
			Revision: input.DraftRevision, Channel: channel, MerchantVersion: 1, MerchantObservedAt: observed,
		},
	}

	return h, ctx, mock.NewMerchantOnboardingDraft(t), mock.NewMerchantOnboardingDraftWriter(t), input, draft
}

func TestGenerateMerchantMasterIssuesExactPDFAndReplaysWithoutConsent(t *testing.T) {
	h, ctx, drafts, draftQ, input, draft := masterGenerationFixture(t)
	drafts.EXPECT().Tx(fakeTx{}).Return(draftQ).Once()
	draftQ.EXPECT().GetByID(ctx, input.MerchantID, input.DraftID).Return(draft, nil).Once()

	out, err := h.uc.GenerateMerchantMaster(ctx, drafts, input)
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, out.Agreement.Status)
	require.Equal(t, model.MerchantMasterAgreementType, out.Agreement.AgreementType)
	require.Nil(t, out.Agreement.GoverningSince)
	require.Nil(t, out.Decision)
	require.Nil(t, out.Acceptance)
	require.Nil(t, out.Agreement.AcceptancePointID)
	require.Contains(t, out.Agreement.DocumentStorageKey, out.Agreement.ID.String()+"/issued.pdf")
	require.Len(t, out.Agreement.DocumentSHA256, 64)
	require.NotContains(t, string(out.Agreement.TermsSnapshot), "merchant_terms")
	require.Contains(t, string(out.Agreement.TermsSnapshot), input.DraftID.String())
	require.Len(t, h.renderer.calls, 1)

	replay, err := h.uc.GenerateMerchantMaster(ctx, drafts, input)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, out.Agreement.ID, replay.Agreement.ID)
	require.Equal(t, out.Agreement.DocumentSHA256, replay.Agreement.DocumentSHA256)
	require.Len(t, h.renderer.calls, 1)

	input.DraftRevision++
	_, err = h.uc.GenerateMerchantMaster(ctx, drafts, input)
	requireCode(t, err, cerr.CodeIdempotencyConflict)
	require.Len(t, h.renderer.calls, 1)
}

func TestGenerateMerchantMasterStopsForUnsealedDraftAndChangedLegalEvidence(t *testing.T) {
	t.Run("unsealed draft", func(t *testing.T) {
		h, ctx, drafts, draftQ, input, draft := masterGenerationFixture(t)
		draft.SealedAt = nil
		drafts.EXPECT().Tx(fakeTx{}).Return(draftQ).Once()
		draftQ.EXPECT().GetByID(ctx, input.MerchantID, input.DraftID).Return(draft, nil).Once()

		_, err := h.uc.GenerateMerchantMaster(ctx, drafts, input)
		requireCode(t, err, cerr.CodeConflict)
		require.Empty(t, h.agreements.agreements)
		require.Empty(t, h.renderer.calls)
	})

	t.Run("legal evidence changes after render", func(t *testing.T) {
		h, ctx, drafts, draftQ, input, draft := masterGenerationFixture(t)
		h.uc.generationSource = &masterFixtureSource{failRevalidation: 2}
		drafts.EXPECT().Tx(fakeTx{}).Return(draftQ).Once()
		draftQ.EXPECT().GetByID(ctx, input.MerchantID, input.DraftID).Return(draft, nil).Once()

		_, err := h.uc.GenerateMerchantMaster(ctx, drafts, input)
		requireCode(t, err, cerr.CodeConflict)
		require.Len(t, h.renderer.calls, 1)
		require.Len(t, h.agreements.agreements, 1)
		for _, reservation := range h.agreements.agreements {
			require.Equal(t, model.DraftAgreementStatus, reservation.Status)
			require.Empty(t, reservation.DocumentStorageKey)
		}
	})

	t.Run("read-only administrator", func(t *testing.T) {
		h, _, drafts, _, input, _ := masterGenerationFixture(t)
		ctx := permission.WithAuthContext(context.Background(), permission.AuthContext{
			SubjectID: h.admin, Permissions: []string{permission.AgreementsReadAny.Code},
		})

		_, err := h.uc.GenerateMerchantMaster(ctx, drafts, input)
		requireCode(t, err, cerr.CodeForbidden)
		require.Empty(t, h.agreements.agreements)
	})
}
