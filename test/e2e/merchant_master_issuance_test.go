//go:build development && e2e

package e2e_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

func TestE2E_MerchantMasterIssuesStoredPDFWithoutConsent(t *testing.T) {
	db := newMerchantFreeDevelopmentDatabase(t)
	base := fakeProviderCheckoutContext(t)
	app := newFakeProviderApp(t, true)
	actor := localFakeProviderActor(permission.AgreementsManageAny)
	ctx := permission.WithAuthContext(base, actor)
	merchant, err := model.ParseExternalMerchantID("11111111-1111-4111-8111-111111111111")
	require.NoError(t, err)
	ref, err := app.External.MerchantReferenceClient.GetMerchant(ctx, merchant)
	require.NoError(t, err)

	now := app.Infrastructure.Clock.Now().UTC()
	createdAt, selectedAt := now.Add(-2*time.Minute), now.Add(-time.Minute)
	draft, err := model.NewMerchantOnboardingDraft(
		model.MerchantOnboardingDraftID(uuid.New()), merchant, actor.SubjectID, createdAt,
	)
	require.NoError(t, err)
	drafts := merchantonboardingdraftrp.New()
	channel := model.SalesChannelSnapshot{
		ID: "synthetic-social", ExternalMerchantID: merchant, Kind: model.SocialMediaSalesChannel,
		Status: model.ActiveSalesChannel, ReferenceVersion: "1", DestinationRevision: "same", ObservedAt: selectedAt,
	}

	err = app.Pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			// These are local synthetic onboarding fixtures. No Outlet or legal
			// consent is created here. The real issuer resolves legal data later.
			profilesQ := app.Repos.MerchantProfile.Tx(tx)
			_, err := profilesQ.Create(
				ctx, merchant, "Synthetic merchant", model.PendingReviewMerchantStatus,
				[]model.FundingModel{}, []model.SettlementModel{}, []model.Currency{},
				model.HighRiskTier, 0, "", 0, model.IRJurisdiction, createdAt, createdAt,
			)
			if err != nil {
				return err
			}

			draftsQ := drafts.Tx(tx)
			if _, err := draftsQ.Insert(ctx, draft); err != nil {
				return err
			}

			draft, err = draftsQ.SelectChannel(ctx, repo.MerchantOnboardingDraftSelection{
				DraftID: draft.ID, Owner: merchant, ExpectedRevision: draft.Revision, ChannelID: channel.ID,
				Observation: channel, Actor: actor.SubjectID, At: selectedAt,
			})
			if err != nil {
				return err
			}

			yes, no := true, false
			submission, err := draft.PrepareInitialSubmission(draft.Revision, model.InitialMerchantRegistrationFacts{
				Owner: merchant, Individual: &yes, BaseRegistered: &yes, HasPhysicalOutlet: &no,
				MerchantVersion: ref.AggregateVersion, ObservedAt: selectedAt,
			}, channel)
			if err != nil {
				return err
			}

			draft, err = draftsQ.Seal(ctx, submission, actor.SubjectID, now)
			return err
		})
	})
	require.NoError(t, err)

	agreements := app.UseCases.Agreement
	tmpl, err := agreements.CreateTemplate(ctx, agreementuc.CreateTemplateInput{
		CommandID: uuid.New(), Code: "master_e2e", AgreementType: model.MerchantMasterAgreementType,
		Name: "Synthetic Master", Actor: actor.SubjectID,
	})
	require.NoError(t, err)
	version, err := agreements.CreateVersion(ctx, agreementuc.CreateVersionInput{
		CommandID: uuid.New(), TemplateID: tmpl.ID, Actor: actor.SubjectID,
		HTMLBody: "<html lang=\"fa\" dir=\"rtl\"><body><h1>قرارداد اصلی آزمایشی</h1><p>{{.Party.name}}</p></body></html>",
	})
	require.NoError(t, err)
	_, err = agreements.PublishVersion(ctx, agreementuc.PublishVersionInput{
		CommandID: uuid.New(), TemplateID: tmpl.ID, Version: version.Version, Actor: actor.SubjectID,
	})
	require.NoError(t, err)
	_, err = agreements.ActivateTemplate(ctx, agreementuc.ActivateTemplateInput{
		CommandID: uuid.New(), TemplateID: tmpl.ID, Version: version.Version, Actor: actor.SubjectID,
	})
	require.NoError(t, err)

	command := agreementuc.GenerateMerchantMasterInput{
		CommandID: uuid.New(), MerchantID: merchant, DraftID: draft.ID, DraftRevision: draft.Revision, TemplateCode: tmpl.Code,
	}
	issued, err := agreements.GenerateMerchantMaster(ctx, drafts, command)
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, issued.Agreement.Status)
	require.Nil(t, issued.Acceptance)
	require.Nil(t, issued.Agreement.GoverningSince)

	document, err := agreements.GetDocument(ctx, issued.Agreement.ID)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(document.Content, []byte("%PDF-")))
	require.Equal(t, issued.Agreement.DocumentSHA256, document.SHA256)

	replay, err := agreements.GenerateMerchantMaster(ctx, drafts, command)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, issued.Agreement.ID, replay.Agreement.ID)
	require.Equal(t, document.SHA256, replay.Agreement.DocumentSHA256)

	var consents, outlets, governing int
	err = db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM bnpl.agreement_acceptances WHERE agreement_id=$1),
		(SELECT count(*) FROM bnpl.merchant_outlets),
		(SELECT count(*) FROM bnpl.agreements WHERE id=$1 AND governing_since IS NOT NULL)`,
		issued.Agreement.ID,
	).Scan(&consents, &outlets, &governing)
	require.NoError(t, err)
	require.Zero(t, consents+outlets+governing)
}
