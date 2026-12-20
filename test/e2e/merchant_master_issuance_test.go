//go:build development && e2e

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

func TestE2E_DevelopmentMerchantMasterHTTPFlow(t *testing.T) {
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

	client := onboardingHTTP{t: t, router: newFakeProviderEngine(t, app)}
	issueHeaders := onboardingCommand(actor)
	issueBody := map[string]any{
		"merchant_id": merchant, "draft_id": draft.ID, "draft_revision": draft.Revision, "template_code": tmpl.Code,
	}
	const issuePath = "/admin/agreements/merchant-master/issue"
	client.post(issuePath, onboardingCommand(localFakeProviderActor(permission.AgreementsReadAny)), issueBody, http.StatusForbidden)

	type documentInfo struct {
		ID           model.AgreementID `json:"id"`
		SHA          string            `json:"document_sha256"`
		Status       string            `json:"status"`
		DocumentPath string            `json:"document_path"`
	}

	var created, replay struct{ Data documentInfo }
	client.decode(client.post(issuePath, issueHeaders, issueBody, http.StatusCreated), &created)
	client.decode(client.post(issuePath, issueHeaders, issueBody, http.StatusOK), &replay)
	require.Equal(t, created, replay)
	require.Equal(t, string(model.PendingAcceptanceAgreementStatus), created.Data.Status)

	readActor := localFakeProviderActor(permission.AgreementsReadMerchant)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	readHeaders := onboardingWorkspaceHeaders(readActor, merchant, scope)
	var listed struct{ Data []documentInfo }
	client.decode(callFakePartnerCheckout(t, client.router, fakePartnerRequest{
		method: http.MethodGet, path: "/api/v1/merchant/master-agreements", headers: readHeaders, status: http.StatusOK,
	}), &listed)
	require.Equal(t, []documentInfo{created.Data}, listed.Data)

	pdf := callFakePartnerCheckout(t, client.router, fakePartnerRequest{
		method: http.MethodGet, path: created.Data.DocumentPath, headers: readHeaders, status: http.StatusOK,
	})
	require.True(t, bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-")))
	require.Equal(t, "application/pdf", pdf.Header().Get("Content-Type"))
	require.Equal(t, created.Data.SHA, pdf.Header().Get("X-Document-Sha256"))
	require.Equal(t, created.Data.SHA, fmt.Sprintf("%x", sha256.Sum256(pdf.Body.Bytes())))
	issuedID := created.Data.ID

	var consents, outlets, governing int
	err = db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM bnpl.agreement_acceptances WHERE agreement_id=$1),
		(SELECT count(*) FROM bnpl.merchant_outlets),
		(SELECT count(*) FROM bnpl.agreements WHERE id=$1 AND governing_since IS NOT NULL)`,
		issuedID,
	).Scan(&consents, &outlets, &governing)
	require.NoError(t, err)
	require.Zero(t, consents+outlets+governing)

	var acknowledgments int
	err = db.QueryRow(ctx, "SELECT count(*) FROM bnpl.merchant_master_consents WHERE agreement_id=$1", issuedID).Scan(&acknowledgments)
	require.NoError(t, err)
	require.Zero(t, acknowledgments, "issuing an exact PDF must not imply consent")

	access, err := agreementuc.NewMerchantAccess(agreements, app.Pool, app.Repos.MerchantProfile)
	require.NoError(t, err)
	acceptingActor := localFakeProviderActor(permission.AgreementsAcceptMerchant)
	acceptingActor.SubjectID = model.SubjectID(ref.ContractingSubjectID.UUID())
	acceptingCtx := permission.WithAuthContext(base, acceptingActor)
	merchantCtx := permission.WithMerchantWorkspace(acceptingCtx, permission.MerchantWorkspace{
		MerchantID: merchant, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	selectedCtx := permission.WithMerchantWorkspace(acceptingCtx, permission.MerchantWorkspace{
		MerchantID: merchant, Scope: model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets},
	})
	ack := model.PointTermsAcknowledgment{
		Accepted: true, AgreementID: issuedID, TemplateID: tmpl.ID,
		TemplateVersion: version.Version, DocumentSHA256: created.Data.SHA,
	}
	consentCommand := uuid.New()
	acceptPath := "/merchant/master-agreements/" + issuedID.String() + "/accept"
	acceptHeaders := withHeader(onboardingWorkspaceHeaders(acceptingActor, merchant, scope), header.IdempotencyKey, consentCommand.String())
	acceptBody := map[string]any{
		"accepted": true, "template_id": ack.TemplateID, "template_version": ack.TemplateVersion, "document_sha256": ack.DocumentSHA256,
	}
	client.post(acceptPath, withNewCommand(readHeaders), acceptBody, http.StatusForbidden)
	otherWorkspaceMember := localFakeProviderActor(permission.AgreementsAcceptMerchant)
	client.post(acceptPath, withNewCommand(onboardingWorkspaceHeaders(otherWorkspaceMember, merchant, scope)), acceptBody, http.StatusForbidden)

	otherMerchant := model.ExternalMerchantID(uuid.New())
	client.post(acceptPath, withNewCommand(onboardingWorkspaceHeaders(acceptingActor, otherMerchant, scope)), acceptBody, http.StatusNotFound)

	_, err = access.RecordMerchantMasterConsent(selectedCtx, merchant, consentCommand, ack)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)

	unaccepted := ack
	unaccepted.Accepted = false
	_, err = access.RecordMerchantMasterConsent(merchantCtx, merchant, consentCommand, unaccepted)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "%v", err)

	stale := ack
	stale.DocumentSHA256 = strings.Repeat("a", 64)
	_, err = access.RecordMerchantMasterConsent(merchantCtx, merchant, consentCommand, stale)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	acceptBody["document_sha256"] = stale.DocumentSHA256
	client.post(acceptPath, acceptHeaders, acceptBody, http.StatusConflict)
	acceptBody["document_sha256"] = ack.DocumentSHA256
	var httpReceipt, httpReplay struct {
		Data struct {
			CommandID   uuid.UUID         `json:"command_id"`
			AgreementID model.AgreementID `json:"agreement_id"`
			SHA         string            `json:"document_sha256"`
			At          time.Time         `json:"acknowledged_at"`
		}
	}
	client.decode(client.post(acceptPath, acceptHeaders, acceptBody, http.StatusOK), &httpReceipt)
	client.decode(client.post(acceptPath, acceptHeaders, acceptBody, http.StatusOK), &httpReplay)
	require.Equal(t, httpReceipt, httpReplay)
	require.Equal(t, consentCommand, httpReceipt.Data.CommandID)
	require.Equal(t, issuedID, httpReceipt.Data.AgreementID)
	require.Equal(t, created.Data.SHA, httpReceipt.Data.SHA)
	require.False(t, httpReceipt.Data.At.IsZero())

	type result struct {
		receipt model.MerchantMasterConsent
		err     error
	}

	got := make(chan result, 2)
	for range 2 {
		go func() {
			r, e := access.RecordMerchantMasterConsent(merchantCtx, merchant, consentCommand, ack)
			got <- result{r, e}
		}()
	}
	first, second := <-got, <-got
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.Equal(t, first.receipt, second.receipt)
	require.Equal(t, consentCommand, first.receipt.CommandID)
	require.Equal(t, ack.DocumentSHA256, first.receipt.Agreement.DocumentSHA256)
	require.Equal(t, acceptingActor.SubjectID, first.receipt.Actor)

	otherActor := acceptingActor
	otherActor.ContextID = model.ContextID(uuid.New())
	differentContext := permission.WithAuthContext(merchantCtx, otherActor)
	_, err = access.RecordMerchantMasterConsent(differentContext, merchant, consentCommand, ack)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
	_, err = access.RecordMerchantMasterConsent(merchantCtx, merchant, consentCommand, stale)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
	_, err = access.RecordMerchantMasterConsent(merchantCtx, merchant, uuid.New(), ack)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	var storedActor model.SubjectID
	var storedDigest, status string
	err = db.QueryRow(ctx, `SELECT c.actor_subject_id,c.document_sha256,a.status FROM bnpl.merchant_master_consents c
		JOIN bnpl.agreements a ON a.id=c.agreement_id WHERE c.command_id=$1`, consentCommand).Scan(&storedActor, &storedDigest, &status)
	require.NoError(t, err)
	require.Equal(t, acceptingActor.SubjectID, storedActor)
	require.Equal(t, created.Data.SHA, storedDigest)
	require.Equal(t, string(model.PendingAcceptanceAgreementStatus), status)

	activation := agreementuc.ActivateMerchantMasterInput{
		CommandID: uuid.New(), AgreementID: issuedID, ConsentCommandID: consentCommand,
	}
	invalid := activation
	invalid.ConsentCommandID = uuid.New()
	_, err = agreements.ActivateMerchantMaster(ctx, invalid)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	selfApprover := acceptingActor
	selfApprover.Permissions = append([]string(nil), actor.Permissions...)
	_, err = agreements.ActivateMerchantMaster(permission.WithAuthContext(base, selfApprover), activation)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)

	activatePath := "/admin/agreements/merchant-master/" + issuedID.String() + "/activate"
	activationBody := map[string]any{"consent_command_id": consentCommand}
	client.post(activatePath, onboardingCommand(localFakeProviderActor(permission.AgreementsReadAny)), activationBody, http.StatusForbidden)
	activationHeaders := withHeader(onboardingHeaders(actor), header.IdempotencyKey, activation.CommandID.String())
	var activatedHTTP struct{ Data documentInfo }
	client.decode(client.post(activatePath, activationHeaders, activationBody, http.StatusOK), &activatedHTTP)
	require.Equal(t, string(model.ActiveAgreementStatus), activatedHTTP.Data.Status)

	activated, err := agreements.ActivateMerchantMaster(ctx, activation)
	require.NoError(t, err)
	require.True(t, activated.Replayed)
	require.Equal(t, model.ActiveAgreementStatus, activated.Agreement.Status)
	require.NotNil(t, activated.Agreement.GoverningSince)
	require.NotNil(t, activated.Decision)
	require.Equal(t, issuedID.UUID(), activated.Decision.TargetID)

	again, err := agreements.ActivateMerchantMaster(ctx, activation)
	require.NoError(t, err)
	require.True(t, again.Replayed)
	require.Equal(t, activated.Decision.ID, again.Decision.ID)

	var points, links int
	err = db.QueryRow(ctx, "SELECT (SELECT count(*) FROM bnpl.merchant_acceptance_points), (SELECT count(*) FROM bnpl.merchant_payment_links)").Scan(&points, &links)
	require.NoError(t, err)
	require.Zero(t, points+links, "a governing Master alone does not activate a point or issue a link")
}
