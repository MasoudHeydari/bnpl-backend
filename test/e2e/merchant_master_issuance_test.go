//go:build development && e2e

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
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
	err = db.QueryRow(ctx, "SELECT count(*) FROM bnpl.merchant_onboarding_consents WHERE agreement_id=$1", issuedID).Scan(&acknowledgments)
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
	err = db.QueryRow(ctx, `SELECT c.actor_subject_id,c.document_sha256,a.status FROM bnpl.merchant_onboarding_consents c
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
	verifyDevelopmentAnnexHTTP(t, ctx, db, app, client, activated.Agreement, merchant, actor, acceptingActor)
}

func verifyDevelopmentAnnexHTTP(
	t *testing.T,
	ctx context.Context,
	db *pgxpool.Pool,
	app *bootstrap.App,
	client onboardingHTTP,
	master model.Agreement,
	merchant model.ExternalMerchantID,
	admin permission.AuthContext,
	signer permission.AuthContext,
) {
	t.Helper()

	point := model.MerchantAcceptancePointID(uuid.New())
	_, err := db.Exec(ctx, `
		INSERT INTO bnpl.merchant_acceptance_points (id,merchant_profile_id,external_merchant_id,
		  external_sales_channel_id,sales_channel_kind,sales_channel_status,reference_version,destination_revision,observed_at)
		VALUES ($1,$2,$3,'synthetic-annex-channel','social_media','active','1','synthetic-destination',now())`,
		point,
		*master.MerchantProfileID,
		merchant,
	)
	require.NoError(t, err)
	var plan model.FinancingPlanID
	var version model.FinancingPlanVersionID
	err = db.QueryRow(ctx, `
		SELECT p.id, v.id FROM bnpl.financing_plans p JOIN bnpl.financing_plan_versions v
		  ON v.plan_id=p.id AND v.version=p.current_version
		WHERE p.status='active' AND v.published_at IS NOT NULL ORDER BY p.code LIMIT 1`,
	).Scan(&plan, &version)
	require.NoError(t, err)
	grant := localFakeProviderActor(permission.MerchantFinancingEligibilitiesManageAny, permission.MerchantPurchaseChannelEligibilitiesManageAny)
	client.post("/admin/merchant/onboarding-points/eligibility", onboardingCommand(grant), map[string]any{
		"merchant_id": merchant, "point_id": point, "plan_id": plan, "plan_version_id": version, "status": "approved",
	}, http.StatusOK)

	seedAnnexPointPolicy(t, ctx, app, point, merchantcommission.FamilyCode, `{"default_rate_bps":123,"channel_rates":{},"currency":"IRR"}`)
	seedAnnexPointPolicy(t, ctx, app, point, merchantsettlement.FamilyCode,
		`{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`,
	)

	template, err := app.UseCases.Agreement.CreateTemplate(ctx, agreementuc.CreateTemplateInput{
		CommandID: uuid.New(), Code: "point_annex_e2e", AgreementType: model.AcceptancePointCommercialAnnexAgreementType,
		Name: "Synthetic point Annex", Actor: admin.SubjectID,
	})
	require.NoError(t, err)
	body, err := app.UseCases.Agreement.CreateVersion(ctx, agreementuc.CreateVersionInput{
		CommandID: uuid.New(), TemplateID: template.ID, Actor: admin.SubjectID,
		HTMLBody: "<html lang=\"fa\" dir=\"rtl\"><body><h1>پیوست آزمایشی نقطهٔ پذیرش</h1><p>{{.Party.name}}</p></body></html>",
	})
	require.NoError(t, err)
	_, err = app.UseCases.Agreement.PublishVersion(ctx, agreementuc.PublishVersionInput{
		CommandID: uuid.New(), TemplateID: template.ID, Version: body.Version, Actor: admin.SubjectID,
	})
	require.NoError(t, err)
	_, err = app.UseCases.Agreement.ActivateTemplate(ctx, agreementuc.ActivateTemplateInput{
		CommandID: uuid.New(), TemplateID: template.ID, Version: body.Version, Actor: admin.SubjectID,
	})
	require.NoError(t, err)

	const reservePath = "/admin/agreements/point-annexes"
	req := map[string]any{
		"merchant_profile_id": master.MerchantProfileID, "point_id": point, "master_id": master.ID,
		"plan_id": plan, "plan_version_id": version, "expected_approval_revision": 1, "template_code": template.Code,
	}
	var annex struct {
		Data struct {
			ID              model.AgreementID         `json:"id"`
			TemplateID      model.AgreementTemplateID `json:"template_id"`
			TemplateVersion int                       `json:"template_version"`
			SHA             string                    `json:"document_sha256"`
			Status          string                    `json:"status"`
			DocumentPath    string                    `json:"document_path"`
		}
	}
	client.decode(client.post(reservePath, onboardingCommand(admin), req, http.StatusOK), &annex)
	adminPath := reservePath + "/" + annex.Data.ID.String()
	client.decode(client.post(adminPath+"/issue", onboardingCommand(admin), nil, http.StatusOK), &annex)
	require.Equal(t, string(model.PendingAcceptanceAgreementStatus), annex.Data.Status)
	require.Len(t, annex.Data.SHA, 64)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	reader := onboardingWorkspaceHeaders(localFakeProviderActor(permission.AgreementsReadMerchant), merchant, scope)
	pdf := callFakePartnerCheckout(t, client.router, fakePartnerRequest{
		method: http.MethodGet, path: annex.Data.DocumentPath, headers: reader, status: http.StatusOK,
	})
	require.True(t, bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-")))
	require.Equal(t, annex.Data.SHA, fmt.Sprintf("%x", sha256.Sum256(pdf.Body.Bytes())))

	acceptPath := "/merchant/point-annexes/" + annex.Data.ID.String() + "/accept"
	ack := map[string]any{
		"accepted": true, "template_id": annex.Data.TemplateID, "template_version": annex.Data.TemplateVersion,
		"document_sha256": annex.Data.SHA,
	}
	other := localFakeProviderActor(permission.AgreementsAcceptMerchant)
	client.post(acceptPath, withNewCommand(onboardingWorkspaceHeaders(other, merchant, scope)), ack, http.StatusForbidden)

	consentID := uuid.New()
	consentHeaders := withHeader(onboardingWorkspaceHeaders(signer, merchant, scope), header.IdempotencyKey, consentID.String())
	client.post(acceptPath, consentHeaders, ack, http.StatusOK)
	approve := map[string]any{"consent_command_id": consentID}
	self := admin
	self.SubjectID = signer.SubjectID
	client.post(adminPath+"/activate", onboardingCommand(self), approve, http.StatusForbidden)
	client.decode(client.post(adminPath+"/activate", onboardingCommand(admin), approve, http.StatusOK), &annex)
	require.Equal(t, string(model.ActiveAgreementStatus), annex.Data.Status)
	verifyClosedPointCheckout(t, ctx, db, app, master, point, merchant, annex.Data.ID, consentID, plan, version)
}

func verifyClosedPointCheckout(
	t *testing.T,
	ctx context.Context,
	db *pgxpool.Pool,
	app *bootstrap.App,
	master model.Agreement,
	point model.MerchantAcceptancePointID,
	merchant model.ExternalMerchantID,
	annexID model.AgreementID,
	consentID uuid.UUID,
	plan model.FinancingPlanID,
	version model.FinancingPlanVersionID,
) {
	t.Helper()

	// Isolated fixture uses a point-bound shadow checkout, not an Outlet or
	// actual payment link issuance. Its status stays unavailable.
	source := model.PointCheckoutSource{
		SessionID: model.CheckoutSessionID(uuid.New()), CustomerID: model.CustomerID(uuid.New()), EvaluationGeneration: 1,
		MerchantProfileID: *master.MerchantProfileID, AcceptancePointID: point, PaymentLinkVersionID: model.MerchantPaymentLinkID(uuid.New()),
	}
	_, err := db.Exec(ctx, `
		INSERT INTO bnpl.merchant_payment_links (
		  id,root_link_id,version,merchant_profile_id,external_merchant_id,merchant_acceptance_point_id,public_token,status,valid_from)
		VALUES ($1,$1,1,$2,$3,$4,gen_random_uuid()::text,'active',now())`,
		source.PaymentLinkVersionID,
		source.MerchantProfileID,
		merchant,
		point,
	)
	require.NoError(t, err)
	_, err = db.Exec(ctx, `
		WITH owner AS (INSERT INTO bnpl.credit_owners(national_code) VALUES ('7149036318') RETURNING id)
		INSERT INTO bnpl.customer_profiles (id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
		SELECT $1,gen_random_uuid(),gen_random_uuid(),id,'IR','active' FROM owner`, source.CustomerID)
	require.NoError(t, err)
	_, err = db.Exec(ctx, `
		INSERT INTO bnpl.checkout_sessions (id,public_token,origin,merchant_profile_id,merchant_acceptance_point_id,
		  purchase_channel,merchant_payment_link_id,customer_id,return_destination,return_url,merchant_order_id,
		  idempotency_key,requested_amount_minor,currency,status,expires_at)
		VALUES ($1,'cs_'||repeat('a',64),'internal',$2,$3,'payment_link',$4,$5,'merchant',
		  'https://example.test/return',gen_random_uuid()::text,gen_random_uuid()::text,1000000,'IRR','unavailable',now()+interval '5 minutes')`,
		source.SessionID,
		source.MerchantProfileID,
		source.AcceptancePointID,
		source.PaymentLinkVersionID,
		source.CustomerID,
	)
	require.NoError(t, err)

	prepare := func(want model.PointCheckoutSource) (agreementuc.PointCheckoutEvidence, error) {
		var evidence agreementuc.PointCheckoutEvidence
		err := app.Pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				checkout := checkoutsessionrp.New().Tx(tx).(repo.CheckoutSessionPointTxQueryer)
				var readErr error
				evidence, readErr = app.UseCases.Agreement.LockPointCheckoutEvidence(
					ctx,
					tx,
					checkout,
					agreementuc.PointAnnexDraftSources{
						Points: merchantacceptancepointrp.New(), Plans: app.Repos.FinancingPlan,
						Policies: app.UseCases.DevelopmentPointAnnexPolicies,
					},
					want,
				)
				return readErr
			})
		})
		return evidence, err
	}

	evidence, err := prepare(source)
	require.NoError(t, err)
	require.Equal(t, source, evidence.Offer.Source)
	require.Equal(t, annexID, evidence.Offer.Annex.ID)
	require.Equal(t, master.ID, evidence.Offer.Master.ID)
	require.Equal(t, plan, evidence.Offer.PlanID)
	require.Equal(t, version, evidence.Offer.PlanVersionID)
	require.Equal(t, model.RateBPS(123), evidence.Offer.CommissionBPS)
	require.Equal(t, consentID, evidence.Legal.AnnexConsentCommandID)
	require.NotEqual(t, consentID, evidence.Legal.MasterConsentCommandID)

	stale := source
	stale.EvaluationGeneration++
	_, err = prepare(stale)
	require.ErrorIs(t, err, agreementuc.ErrPointCheckoutLegalEvidenceRequired)

	_, err = db.Exec(ctx, `
		INSERT INTO bnpl.merchant_point_eligibility_history (acceptance_point_id,merchant_profile_id,financing_plan_id,
		  financing_plan_version_id,channel,status,revision,actor_subject_id,command_id,occurred_at)
		VALUES ($1,$2,$3,$4,'payment_link','revoked',2,gen_random_uuid(),gen_random_uuid(),now())`,
		point,
		source.MerchantProfileID,
		plan,
		version,
	)
	require.NoError(t, err)
	_, err = prepare(source)
	require.ErrorIs(t, err, model.ErrPointTermsNotCovered)
	var status string
	var advanced bool
	err = db.QueryRow(ctx, `SELECT status,decision_id IS NOT NULL OR contract_id IS NOT NULL OR confirmation_attempt_id IS NOT NULL
		FROM bnpl.checkout_sessions WHERE id=$1`, source.SessionID).Scan(&status, &advanced)
	require.NoError(t, err)
	require.Equal(t, "unavailable", status)
	require.False(t, advanced)

}

func seedAnnexPointPolicy(
	t *testing.T, ctx context.Context, app *bootstrap.App, point model.MerchantAcceptancePointID, family, configuration string,
) {
	t.Helper()

	policies := app.UseCases.PolicyManagement
	definition, version := uuid.New(), uuid.New()
	maker, checker := uuid.New(), uuid.New()
	_, err := policies.CreatePolicy(ctx, policymanagementuc.DefinitionInput{
		ID: definition, Family: family, Code: "annex_" + strings.ReplaceAll(definition.String(), "-", "")[:16], Name: "Annex E2E",
	}, maker)
	require.NoError(t, err)
	v, err := policies.CreateVersion(ctx, definition, policymanagementuc.VersionInput{
		ID: version, Version: 1, Configuration: json.RawMessage(configuration),
	}, maker)
	require.NoError(t, err)
	_, err = policies.Publish(ctx, definition, version, policymanagementuc.PublishInput{
		CommandID: uuid.New(), ExpectedRevision: v.Revision, Reason: "Isolated Annex E2E",
	}, checker)
	require.NoError(t, err)
	_, err = policies.Activate(ctx, policymanagementuc.AssignmentInput{
		ID: uuid.New(), Scope: dynamicpolicy.AcceptancePointScope, SubjectID: point.String(), VersionID: version,
		Priority: 1, ValidFrom: app.Infrastructure.Clock.Now(), Reason: "Isolated Annex E2E",
	}, checker)
	require.NoError(t, err)
}
