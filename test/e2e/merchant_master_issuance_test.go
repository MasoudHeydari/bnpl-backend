//go:build development && e2e

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
)

func TestE2E_DevelopmentMerchantMasterHTTPFlow(t *testing.T) {
	for _, planCode := range []string{"pay_in_3", initialPaymentPlanCode} {
		t.Run(planCode, func(t *testing.T) {
			verifyDevelopmentMerchantMasterHTTPFlow(t, planCode)
		})
	}
}

func verifyDevelopmentMerchantMasterHTTPFlow(t *testing.T, planCode string) {
	t.Helper()

	db := newMerchantFreeDevelopmentDatabase(t)
	base := fakeProviderCheckoutContext(t)
	app := newFakeProviderApp(t, true, func(cfg *config.Config) {
		// The fixture freezes a non-zero fee without submitting any payment.
		cfg.Usecases.MerchantSettlement.FinancialCoreFeeEnabled = true
	})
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
	// The Point used by the Annex must have the exact channel and destination
	// revision sealed in its application, as BindOnboardingPoint requires.
	channel, err := testPointCheckoutChannel(merchant, selectedAt).BindingSnapshot()
	require.NoError(t, err)

	// Seed only a pending synthetic Merchant with a currency for later credit
	// evaluation. No Outlet or legal consent is created here.
	_, err = db.Exec(ctx, `
		INSERT INTO bnpl.merchant_profiles (external_merchant_id,display_name,status,currencies,risk_tier,
		  max_tenure_months,jurisdiction,created_at,updated_at)
		VALUES ($1,'Synthetic merchant','pending_review','["IRR"]','high',0,'IR',$2,$2)`,
		merchant, createdAt)
	require.NoError(t, err)

	err = app.Pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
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

			individual, registered, no := model.IndividualMerchantType, model.CompletedBaseRegistration, false
			submission, err := draft.PrepareInitialSubmission(draft.Revision, model.InitialMerchantRegistrationFacts{
				Owner: merchant, MerchantType: &individual, BaseRegistration: &registered, HasPhysicalOutlet: &no,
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
		"external_merchant_id": merchant, "application_id": draft.ID, "expected_draft_revision": draft.Revision, "template_code": tmpl.Code,
	}
	const issuePath = "/admin/master-agreements/issue"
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

	activatePath := "/admin/master-agreements/" + issuedID.String() + "/activate"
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
	verifyDevelopmentAnnexHTTP(
		t,
		ctx,
		db,
		app,
		client,
		activated.Agreement,
		merchant,
		draft.ID,
		actor,
		acceptingActor,
		planCode,
	)
}

func verifyDevelopmentAnnexHTTP(
	t *testing.T,
	ctx context.Context,
	db *pgxpool.Pool,
	app *bootstrap.App,
	client onboardingHTTP,
	master model.Agreement,
	merchant model.ExternalMerchantID,
	draftID model.MerchantOnboardingDraftID,
	admin permission.AuthContext,
	signer permission.AuthContext,
	planCode string,
) {
	t.Helper()

	point := model.MerchantAcceptancePointID(uuid.New())
	channel, err := testPointCheckoutChannel(merchant, app.Infrastructure.Clock.Now().UTC()).BindingSnapshot()
	require.NoError(t, err)

	_, err = db.Exec(ctx, `
		INSERT INTO bnpl.merchant_acceptance_points (id,merchant_profile_id,external_merchant_id,
		  external_sales_channel_id,sales_channel_kind,sales_channel_status,reference_version,destination_revision,observed_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		point,
		*master.MerchantProfileID,
		merchant,
		channel.ID,
		channel.Kind,
		channel.Status,
		channel.ReferenceVersion,
		channel.DestinationRevision,
		channel.ObservedAt,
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
	client.post("/admin/merchant/onboarding/acceptance-points/eligibility", onboardingCommand(grant), map[string]any{
		"external_merchant_id": merchant, "acceptance_point_id": point, "financing_plan_id": plan, "financing_plan_version_id": version, "status": "approved",
	}, http.StatusOK)

	seedAnnexProvisioningPolicy(t, ctx, app)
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

	const reservePath = "/admin/acceptance-point-annexes"
	req := map[string]any{
		"merchant_profile_id": master.MerchantProfileID, "acceptance_point_id": point, "master_agreement_id": master.ID,
		"financing_plan_id": plan, "financing_plan_version_id": version, "expected_approval_revision": 1, "template_code": template.Code,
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

	acceptPath := "/merchant/acceptance-point-annexes/" + annex.Data.ID.String() + "/accept"
	ack := map[string]any{
		"accepted": true, "template_id": annex.Data.TemplateID, "template_version": annex.Data.TemplateVersion,
		"document_sha256": annex.Data.SHA,
	}
	other := localFakeProviderActor(permission.AgreementsAcceptMerchant)
	client.post(acceptPath, withNewCommand(onboardingWorkspaceHeaders(other, merchant, scope)), ack, http.StatusForbidden)

	consentID := uuid.New()
	consentHeaders := withHeader(onboardingWorkspaceHeaders(signer, merchant, scope), header.IdempotencyKey, consentID.String())
	client.post(acceptPath, consentHeaders, ack, http.StatusOK)
	var continuationDraft model.MerchantOnboardingDraftID
	err = db.QueryRow(
		ctx,
		`SELECT draft_id FROM bnpl.merchant_onboarding_continuations WHERE consent_command_id=$1`,
		consentID,
	).Scan(&continuationDraft)
	require.NoError(t, err)
	require.Equal(t, draftID, continuationDraft, "Annex acknowledgment schedules its exact sealed application")
	approve := map[string]any{"consent_command_id": consentID}
	self := admin
	self.SubjectID = signer.SubjectID
	client.post(adminPath+"/activate", onboardingCommand(self), approve, http.StatusForbidden)
	client.decode(client.post(adminPath+"/activate", onboardingCommand(admin), approve, http.StatusOK), &annex)
	require.Equal(t, string(model.ActiveAgreementStatus), annex.Data.Status)
	verifyWizardDocumentDiscovery(t, client, merchant, master.ID, point, annex.Data.ID, annex.Data.SHA)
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

	// The real preparation command persists the outlet-free link. The shadow
	// checkout still cannot create a financial obligation.
	scope := model.MerchantPointPaymentLinkScope{
		MerchantProfileID: *master.MerchantProfileID, ExternalMerchantID: merchant, AcceptancePointID: point,
	}
	link, err := app.UseCases.MerchantPaymentLink.PreparePointLink(
		ctx,
		merchantacceptancepointrp.New(),
		scope,
		uuid.NewString(),
	)
	require.NoError(t, err)
	customer := model.CustomerID(uuid.New())
	subject := model.ExternalSubjectID(uuid.MustParse("8b000001-0000-4000-8000-000000000001"))
	externalCustomer := model.ExternalCustomerID(uuid.MustParse("8a000001-0000-4000-8000-000000000001"))
	_, err = db.Exec(ctx, `
		WITH owner AS (INSERT INTO bnpl.credit_owners(national_code) VALUES ('1000000014') RETURNING id)
		INSERT INTO bnpl.customer_profiles (id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
		SELECT $1,$2,$3,id,'IR','active' FROM owner`, customer, subject, externalCustomer)
	require.NoError(t, err)

	// Operator-issued fixture token remains internal; the buyer command
	// supplies no merchant, outlet or local customer identifiers.
	var pointToken string
	err = db.QueryRow(ctx, "SELECT public_token FROM bnpl.merchant_payment_links WHERE id=$1", link.ID).Scan(&pointToken)
	require.NoError(t, err)
	command := uuid.New()
	startCheckout := func(amount uint64) (model.PointCheckoutSource, error) {
		return app.UseCases.CheckoutSession.PreparePointCheckoutFromLink(ctx, checkoutsessionuc.PointCheckoutFromLinkInput{
			LinkToken: pointToken, Subject: subject, CommandID: command,
			AmountMinor: amount, Currency: model.IRRCurrency,
		})
	}
	_, err = app.UseCases.CheckoutSession.PreparePointCheckoutFromLink(ctx, checkoutsessionuc.PointCheckoutFromLinkInput{
		LinkToken: "invalid-token", Subject: subject, CommandID: uuid.New(),
		AmountMinor: 1000000, Currency: model.IRRCurrency,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	// A deactivated local buyer must not prepare a session even when the
	// provider knows the authenticated subject and its active person link.
	_, err = db.Exec(ctx, "UPDATE bnpl.customer_profiles SET status='deactivated' WHERE id=$1", customer)
	require.NoError(t, err)
	_, err = startCheckout(1000000)
	require.Error(t, err)
	var existing int
	err = db.QueryRow(ctx, "SELECT count(*) FROM bnpl.checkout_sessions WHERE merchant_payment_link_id=$1", link.ID).Scan(&existing)
	require.NoError(t, err)
	require.Zero(t, existing)
	_, err = db.Exec(ctx, "UPDATE bnpl.customer_profiles SET status='active' WHERE id=$1", customer)
	require.NoError(t, err)

	source, err := startCheckout(1000000)
	require.NoError(t, err)
	require.Equal(t, link.ID, source.PaymentLinkVersionID)
	require.Equal(t, point, source.AcceptancePointID)
	require.Equal(t, customer, source.CustomerID)
	replayed, err := startCheckout(1000000)
	require.NoError(t, err)
	require.Equal(t, source, replayed)
	_, err = startCheckout(2000000)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)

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

	makeFakeProviderPolicy(
		t,
		app,
		localFakeProviderActor(),
		localFakeProviderActor(),
		configuredcheckout.FamilyCode,
		"merchant_profile",
		scope.MerchantProfileID.String(),
		strings.Replace(fakeProviderCheckoutPolicyJSON, initialPaymentPlanCode, evidence.Offer.PlanCode, 1),
	)
	annexSources := agreementuc.PointAnnexDraftSources{
		Points: merchantacceptancepointrp.New(), Plans: app.Repos.FinancingPlan,
		Policies: app.UseCases.DevelopmentPointAnnexPolicies,
	}
	evaluation, err := app.UseCases.CheckoutSession.EvaluatePreparedPointCheckout(
		ctx,
		app.UseCases.Agreement,
		annexSources,
		source,
		subject,
		model.PayInInstallmentsCreditKind,
	)
	require.NoError(t, err)
	require.Equal(t, evidence.Offer.PlanVersionID, evaluation.Plan.FinancingPlanVersionID)
	require.Equal(t, model.DeniedDecisionOutcome, evaluation.Eligibility.Outcome)
	require.Contains(t, evaluation.Eligibility.ReasonCodes, model.MerchantProfileNotActiveDecisionReason)

	_, err = app.UseCases.CheckoutSession.EvaluatePreparedPointCheckout(
		ctx,
		app.UseCases.Agreement,
		annexSources,
		source,
		model.ExternalSubjectID(uuid.New()),
		model.PayInInstallmentsCreditKind,
	)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	// This path uses the actual policy evaluation and Decision writer. The
	// synthetic merchant is still pending, so the result must be a denial.
	declinedSource, err := app.UseCases.CheckoutSession.PreparePointCheckout(
		ctx,
		scope,
		link.ID,
		customer,
		uuid.New(),
		1000000,
		model.IRRCurrency,
	)
	require.NoError(t, err)
	createDenied := func(kind model.CreditKind, actor model.ExternalSubjectID) (decisionuc.CreateOutput, error) {
		return app.UseCases.CheckoutSession.CreatePreparedPointCheckoutDecision(
			ctx,
			app.UseCases.Agreement,
			annexSources,
			declinedSource,
			actor,
			kind,
		)
	}
	_, err = createDenied(model.PayInInstallmentsCreditKind, model.ExternalSubjectID(uuid.New()))
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	declined, err := createDenied(model.PayInInstallmentsCreditKind, subject)
	require.NoError(t, err)
	require.Equal(t, decisionuc.CreateResultCreated, declined.Result)
	require.Equal(t, model.DeniedDecisionOutcome, declined.Decision.Outcome)
	require.Contains(t, declined.Decision.ReasonCodes, model.MerchantProfileNotActiveDecisionReason)
	require.Nil(t, declined.InstallmentOffer)
	require.Nil(t, declined.CheckoutAction)
	_, err = createDenied(model.PayNextMonthCreditKind, subject)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)

	var persistedLink model.MerchantPaymentLinkID
	var persistedPlan model.FinancingPlanVersionID
	var noContract bool
	err = db.QueryRow(ctx, `
		SELECT d.payment_link_version_id,d.financing_plan_version_id,s.contract_id IS NULL AND s.confirmation_attempt_id IS NULL
		FROM bnpl.checkout_point_decision_sources d
		JOIN bnpl.checkout_sessions s ON s.id=d.checkout_session_id AND s.decision_id=d.decision_id
		WHERE d.decision_id=$1`, declined.Decision.ID).Scan(&persistedLink, &persistedPlan, &noContract)
	require.NoError(t, err)
	require.Equal(t, link.ID, persistedLink)
	require.Equal(t, evidence.Offer.PlanVersionID, persistedPlan)
	require.True(t, noContract)

	var pointSnapshot model.MerchantAcceptancePoint
	err = app.Pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		pointsQ := merchantacceptancepointrp.New().Conn(conn)
		stored, err := pointsQ.GetByID(ctx, scope.MerchantProfileID, scope.AcceptancePointID)
		if err != nil {
			return err
		}

		pointSnapshot = stored

		return nil
	})
	require.NoError(t, err)
	review := contractuc.PointContractReviewSources{
		Agreements: app.UseCases.Agreement, Annex: annexSources,
		ReadChannel: func(_ context.Context, owner model.ExternalMerchantID, channel model.ExternalSalesChannelID) (model.SalesChannelSnapshot, error) {
			require.Equal(t, scope.ExternalMerchantID, owner)
			require.Equal(t, pointSnapshot.SalesChannel.ID, channel)
			observed := pointSnapshot.SalesChannel
			observed.ObservedAt = app.Infrastructure.Clock.Now().UTC()

			return observed, nil
		},
	}
	_, err = app.UseCases.Contract.ReviewPointCheckoutContract(
		ctx,
		review,
		contractuc.PointContractReviewInput{Checkout: declinedSource, DecisionID: declined.Decision.ID, Subject: subject},
	)
	require.ErrorContains(t, err, "point checkout decision does not allow a contract")

	deniedCommitment, err := app.UseCases.CheckoutSession.PreparePointCheckoutCommitment(
		ctx,
		checkoutsessionuc.PointCommitmentSources{
			Contracts: app.UseCases.Contract,
			Preparation: contractuc.PointContractPreparationSources{
				Review: review, Settlement: app.UseCases.MerchantSettlement,
				ReadSettlementDestination: func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
					t.Fatal("a denied Decision must not reach settlement readiness")
					return model.SettlementDestinationReference{}, nil
				},
			},
		},
		checkoutsessionuc.PointCommitmentInput{Checkout: declinedSource, Subject: subject, Kind: model.PayInInstallmentsCreditKind},
	)
	require.NoError(t, err)
	require.Equal(t, declined.Decision.ID, deniedCommitment.Decision.Decision.ID)
	require.Nil(t, deniedCommitment.Prepared)

	assertPointDecisionAndContractSource(
		t,
		ctx,
		db,
		app,
		evidence,
		merchant,
		subject,
	)

	// Even a direct writer with the exact declined allocation cannot create a
	// contract. The test account above ensures
	// no unrelated foreign key or missing row masks this rejection.
	_, err = db.Exec(ctx, `
		INSERT INTO bnpl.contracts (
			decision_id,checkout_key,customer_id,credit_account_id,merchant_profile_id,point_checkout_session_id,
			purchase_channel,credit_kind,financing_plan_version_id,financing_plan_code,agreement_id,
			agreement_template_id,agreement_template_version,currency,requested_amount_minor,
			approved_financed_amount_minor,upfront_amount_minor,installment_count,
			payable_now_amount_minor,remaining_principal_amount_minor,status,expires_at
		)
		SELECT a.decision_id,a.checkout_key,a.customer_id,ca.id,a.merchant_profile_id,s.checkout_session_id,
			a.purchase_channel,a.credit_kind,a.financing_plan_version_id,a.financing_plan_code,a.agreement_id,
			a.agreement_template_id,a.agreement_template_version,a.currency,a.requested_amount_minor,
			a.approved_financed_amount_minor,a.upfront_amount_minor,a.installment_count,
			0,0,'payment_pending',a.expires_at
		FROM bnpl.checkout_decision_allocations a
		JOIN bnpl.checkout_point_decision_sources s ON s.decision_id=a.decision_id
		JOIN bnpl.credit_accounts ca ON ca.customer_id=a.customer_id AND ca.credit_kind=a.credit_kind AND ca.currency=a.currency
		WHERE a.decision_id=$1`, declined.Decision.ID)
	require.ErrorContains(t, err, "contract does not match its immutable point decision source")

	stale := source
	stale.EvaluationGeneration++
	_, err = prepare(stale)
	require.ErrorIs(t, err, agreementuc.ErrPointCheckoutLegalEvidenceRequired)

	_, err = db.Exec(ctx, `
		INSERT INTO bnpl.merchant_point_eligibility_history (acceptance_point_id,merchant_profile_id,financing_plan_id,
		  financing_plan_version_id,channel,status,revision,actor_subject_id,command_id,occurred_at,source)
		VALUES ($1,$2,$3,$4,'payment_link','revoked',2,gen_random_uuid(),gen_random_uuid(),now(),'administrator')`,
		point,
		source.MerchantProfileID,
		plan,
		version,
	)
	require.NoError(t, err)
	_, err = prepare(source)
	require.ErrorIs(t, err, model.ErrPointTermsNotCovered)

	historical, err := createDenied(model.PayInInstallmentsCreditKind, subject)
	require.NoError(t, err)
	require.Equal(t, decisionuc.CreateResultAlreadyExists, historical.Result)
	require.Equal(t, declined.Decision.ID, historical.Decision.ID)
	require.Nil(t, historical.CheckoutAction)
	var status string
	var bound, paymentAttempt bool
	err = db.QueryRow(ctx, `SELECT status,decision_id IS NOT NULL AND contract_id IS NOT NULL,confirmation_attempt_id IS NOT NULL
		FROM bnpl.checkout_sessions WHERE id=$1`, source.SessionID).Scan(&status, &bound, &paymentAttempt)
	require.NoError(t, err)
	require.Equal(t, "unavailable", status)
	require.True(t, bound)
	require.False(t, paymentAttempt)

	_, err = app.UseCases.MerchantPaymentLink.RevokePreparedPointLink(ctx, merchantacceptancepointrp.New(), scope, link.RootLinkID)
	require.NoError(t, err)
	_, err = startCheckout(1000000)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	// A lost response can be recovered after link revocation and commercial
	// policy withdrawal even when no external provider is configured.
	offline := checkoutsessionuc.PointCommitmentSources{}
	retry := checkoutsessionuc.PointCommitmentInput{Checkout: source, Subject: subject, Kind: model.PayInInstallmentsCreditKind}
	outcome, err := app.UseCases.CheckoutSession.ResumePointCheckoutCommitment(ctx, offline, retry)
	require.NoError(t, err)
	require.Equal(t, model.ApprovedDecisionOutcome, outcome.Outcome)
	require.Equal(t, model.PaymentPendingContractStatus, outcome.ContractStatus)
	require.False(t, outcome.ContractID.IsZero())

	buyerMismatch := retry
	buyerMismatch.Subject = model.ExternalSubjectID(uuid.New())
	_, err = app.UseCases.CheckoutSession.ResumePointCheckoutCommitment(ctx, offline, buyerMismatch)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	staleRetry := retry
	staleRetry.Checkout.EvaluationGeneration++
	_, err = app.UseCases.CheckoutSession.ResumePointCheckoutCommitment(ctx, offline, staleRetry)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	changedKind := retry
	changedKind.Kind = model.PayNextMonthCreditKind
	_, err = app.UseCases.CheckoutSession.ResumePointCheckoutCommitment(ctx, offline, changedKind)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)

	deniedRetry := retry
	deniedRetry.Checkout = declinedSource
	deniedProgress, err := app.UseCases.CheckoutSession.ResumePointCheckoutCommitment(ctx, offline, deniedRetry)
	require.NoError(t, err)
	require.Equal(t, declined.Decision.ID, deniedProgress.DecisionID)
	require.Equal(t, model.DeniedDecisionOutcome, deniedProgress.Outcome)
	require.True(t, deniedProgress.ContractID.IsZero())
}

func assertPointDecisionAndContractSource(
	t *testing.T,
	ctx context.Context,
	db *pgxpool.Pool,
	app *bootstrap.App,
	evidence agreementuc.PointCheckoutEvidence,
	merchant model.ExternalMerchantID,
	subject model.ExternalSubjectID,
) {
	t.Helper()

	offer := evidence.Offer
	source := offer.Source
	now := time.Now().UTC()
	const amount = 1000000
	// Only account capacity and the Merchant's local commercial state are
	// fixtures. BNPL must make the approval and build its installments itself.
	_, err := db.Exec(ctx, `
		INSERT INTO bnpl.credit_accounts (id,customer_id,credit_kind,currency,status,effective_from,limit_amount_minor)
		VALUES ($1,$2,'pay_in_installments','IRR','active',$3,5000000)`, uuid.New(), source.CustomerID, now)
	require.NoError(t, err)
	_, err = db.Exec(ctx, `UPDATE bnpl.merchant_profiles SET status='active' WHERE id=$1`, source.MerchantProfileID)
	require.NoError(t, err)

	maker, checker := localFakeProviderActor(), localFakeProviderActor()
	makeFakeProviderPolicy(
		t,
		app,
		maker,
		checker,
		customerfinancingfee.FamilyCode,
		"merchant_profile",
		source.MerchantProfileID.String(),
		`{"first_installment_rate_bps":0,"subsequent_installment_rate_bps":0,"currency":"IRR"}`,
	)
	collections, err := json.Marshal(collectionsv3.New(app.Infrastructure.Clock.BusinessLocation()).Configuration())
	require.NoError(t, err)
	makeFakeProviderPolicy(
		t,
		app,
		maker,
		checker,
		collectionsv3.FamilyCode,
		"global",
		"*",
		string(collections),
	)

	input := checkoutsessionuc.PointCommitmentInput{Checkout: source, Subject: subject, Kind: model.PayInInstallmentsCreditKind}
	// With official readiness wired, the original deliberately stale
	// Merchant fixture is now the preflight blocker, not a missing FC client.
	_, err = app.PreparePointCheckoutCommitment(ctx, input)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable), "%v", err)
	require.ErrorContains(t, err, "invalid sales channel observation time")
	var count int
	err = db.QueryRow(ctx, "SELECT count(*) FROM bnpl.contracts WHERE point_checkout_session_id=$1", source.SessionID).Scan(&count)
	require.NoError(t, err)
	require.Zero(t, count)

	destination := model.SettlementDestinationReference{
		ID:         model.ExternalSettlementDestinationID{1},
		Version:    2,
		ObservedAt: app.Infrastructure.Clock.Now().UTC().Truncate(time.Microsecond),
	}
	observed := model.SettlementDestinationReference{}
	observations := 0
	originalCheckout := app.External.CheckoutPaymentClient
	originalChannels := app.External.MerchantSalesChannels
	defer func() {
		app.External.CheckoutPaymentClient = originalCheckout
		app.External.MerchantSalesChannels = originalChannels
	}()

	app.External.MerchantSalesChannels = pointCheckoutMerchantFixture{
		SalesChannelReferenceClient: originalChannels,
		reference:                   testPointCheckoutChannel(merchant, app.Infrastructure.Clock.Now().UTC()),
	}
	app.External.CheckoutPaymentClient = pointCheckoutFCFixture{
		Client: originalCheckout,
		read: func(_ context.Context, owner model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
			require.Equal(t, merchant, owner)
			observations++

			return observed, nil
		},
	}
	_, err = app.PreparePointCheckoutCommitment(ctx, input)
	require.ErrorContains(t, err, "invalid settlement destination observation")
	err = db.QueryRow(ctx, "SELECT count(*) FROM bnpl.contracts WHERE point_checkout_session_id=$1", source.SessionID).Scan(&count)
	require.NoError(t, err)
	require.Zero(t, count)
	observed = destination
	if offer.InitialPaymentRequired {
		var validReturnURL string
		err = db.QueryRow(ctx, "SELECT return_url FROM bnpl.checkout_sessions WHERE id=$1", source.SessionID).Scan(&validReturnURL)
		require.NoError(t, err)
		_, err = db.Exec(ctx, "UPDATE bnpl.checkout_sessions SET return_url='invalid' WHERE id=$1", source.SessionID)
		require.NoError(t, err)

		_, err = app.PreparePointCheckoutCommitment(ctx, input)
		require.ErrorContains(t, err, "invalid hosted payment link return destination")
		err = db.QueryRow(ctx, `SELECT
		    (SELECT count(*) FROM bnpl.contracts WHERE point_checkout_session_id=$1) +
		    (SELECT count(*) FROM bnpl.installments WHERE decision_id=(SELECT decision_id FROM bnpl.checkout_sessions WHERE id=$1) AND contract_id IS NOT NULL)`,
			source.SessionID).Scan(&count)
		require.NoError(t, err)
		require.Zero(t, count, "late attempt failure must roll back the entire first commitment")

		_, err = db.Exec(ctx, "UPDATE bnpl.checkout_sessions SET return_url=$2 WHERE id=$1", source.SessionID, validReturnURL)
		require.NoError(t, err)
	}

	// Recover an interrupted preparation through the normal guarded writer,
	// then verify that another preparation reuses the already bound result.
	progress, err := app.ResumePointCheckoutCommitment(ctx, input)
	require.NoError(t, err)
	require.Equal(t, model.ApprovedDecisionOutcome, progress.Outcome)

	require.Equal(t, destination, progress.SettlementDestination)

	// A replacement destination observed by FC is not adopted by this checkout.
	observed.Version = 3
	beforeReplay := observations
	recovered, err := app.ResumePointCheckoutCommitment(ctx, input)
	require.NoError(t, err)
	require.Equal(t, progress, recovered)
	require.Equal(t, beforeReplay, observations, "durable recovery must not call readiness")

	result, err := app.PreparePointCheckoutCommitment(ctx, input)
	require.NoError(t, err)
	require.Equal(t, model.ApprovedDecisionOutcome, result.Decision.Decision.Outcome, "%v", result.Decision.Decision.ReasonCodes)
	require.NotNil(t, result.Prepared)
	prepared := *result.Prepared
	decision := result.Decision.Decision.ID
	require.Equal(t, contractuc.CreateContractResultAlreadyExists, prepared.Result)
	require.Equal(t, progress.ContractID, prepared.Contract.ID)
	require.Equal(t, progress.DecisionID, decision)
	storedContract := prepared.Contract
	require.NotNil(t, storedContract.PointCheckoutSessionID)
	require.Equal(t, source.SessionID, *storedContract.PointCheckoutSessionID)
	require.Nil(t, storedContract.MerchantOutletID)
	require.Equal(t, model.PaymentPendingContractStatus, storedContract.Status)
	require.Equal(t, offer.InitialPaymentRequired, prepared.PaymentRequired)
	require.Equal(t, !offer.InitialPaymentRequired, prepared.PaymentAttempt.ID.IsZero())
	repeated, err := app.PreparePointCheckoutCommitment(ctx, input)
	require.NoError(t, err)
	require.NotNil(t, repeated.Prepared)
	require.Equal(t, decisionuc.CreateResultAlreadyExists, repeated.Decision.Result)
	replay := *repeated.Prepared
	require.Equal(t, contractuc.CreateContractResultAlreadyExists, replay.Result)
	require.Equal(t, storedContract.ID, replay.Contract.ID)
	require.Equal(t, prepared.PaymentAttempt.ID, replay.PaymentAttempt.ID)
	var retainedVersion int64
	err = db.QueryRow(ctx, "SELECT settlement_destination_version FROM bnpl.checkout_sessions WHERE id=$1", source.SessionID).Scan(&retainedVersion)
	require.NoError(t, err)
	require.Equal(t, destination.Version, retainedVersion)
	_, err = db.Exec(ctx, "UPDATE bnpl.checkout_sessions SET settlement_destination_version=3 WHERE id=$1", source.SessionID)
	require.ErrorContains(t, err, "point checkout settlement destination is immutable")

	_, err = app.UseCases.Contract.SubmitPreparedCheckoutFulfillment(ctx, prepared)
	require.ErrorContains(t, err, "point checkout financial admission is unavailable")

	other, err := app.UseCases.CheckoutSession.PreparePointCheckout(
		ctx,
		model.MerchantPointPaymentLinkScope{
			MerchantProfileID: source.MerchantProfileID, AcceptancePointID: source.AcceptancePointID, ExternalMerchantID: merchant,
		},
		source.PaymentLinkVersionID,
		source.CustomerID,
		uuid.New(),
		amount,
		offer.Currency,
	)
	require.NoError(t, err)
	_, err = db.Exec(ctx, "UPDATE bnpl.checkout_sessions SET decision_id=$1 WHERE id=$2", decision, other.SessionID)
	require.ErrorContains(t, err, "chk_checkout_sessions_point_decision_selection")
	// Supplying the complete selection satisfies the selection shape check,
	// but the original decision still belongs to another checkout.
	_, err = db.Exec(ctx, "UPDATE bnpl.checkout_sessions SET decision_id=$1, selected_point_plan_id=$2, selected_point_plan_version_id=$3, selected_credit_kind=$4 WHERE id=$5",
		decision, offer.PlanID, offer.PlanVersionID, model.PayInInstallmentsCreditKind, other.SessionID)
	require.ErrorContains(t, err, "fk_checkout_point_bound_decision")
	var stillUnbound bool
	require.NoError(t, db.QueryRow(ctx, "SELECT decision_id IS NULL AND selected_point_plan_version_id IS NULL FROM bnpl.checkout_sessions WHERE id=$1", other.SessionID).Scan(&stillUnbound))
	require.True(t, stillUnbound)

	var checkoutStatus string
	err = db.QueryRow(ctx, "SELECT status FROM bnpl.checkout_sessions WHERE id=$1 AND contract_id=$2 AND confirmation_attempt_id IS NULL",
		source.SessionID, storedContract.ID).Scan(&checkoutStatus)
	require.NoError(t, err)
	require.Equal(t, "unavailable", checkoutStatus)

	quote, err := app.UseCases.MerchantSettlement.QuoteActivation(ctx, storedContract)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(123), quote.CommissionRateBPS)
	require.EqualValues(t, 12300, quote.MerchantTransactionFeeAmountMinor())
	require.Equal(t, offer.SettlementPolicy.ID, quote.SettlementPolicy.ID)
	require.Equal(t, offer.SettlementPolicy.Version, quote.SettlementPolicy.Version)

	var (
		scopeName string
		pointID   string
	)
	err = db.QueryRow(ctx, `SELECT selection_evidence #>> '{0,selected,0,scope}',
		selection_evidence #>> '{1,selected,0,subject_id}'
		FROM bnpl.merchant_commission_quotes WHERE contract_id=$1`, storedContract.ID).Scan(&scopeName, &pointID)
	require.NoError(t, err)
	require.Equal(t, dynamicpolicy.AcceptancePointScope, scopeName)
	require.Equal(t, source.AcceptancePointID.String(), pointID)

	_, err = db.Exec(ctx, "UPDATE bnpl.checkout_point_decision_sources SET evaluation_generation=evaluation_generation+1 WHERE decision_id=$1", decision)
	require.ErrorContains(t, err, "point decision attribution is immutable")
}

func seedAnnexPointPolicy(
	t *testing.T, ctx context.Context, app *bootstrap.App, point model.MerchantAcceptancePointID, family, configuration string,
) {
	t.Helper()

	seedAnnexPolicy(t, ctx, app, dynamicpolicy.AcceptancePointScope, point.String(), family, configuration)
}

func seedAnnexProvisioningPolicy(t *testing.T, ctx context.Context, app *bootstrap.App) {
	t.Helper()
	seedAnnexPolicy(t, ctx, app, "global", "*", "merchant_provisioning", `{"max_amount_minor":5000000000,"max_tenure_months":12,"enable_installments":true,"enable_monthly":true}`)
}

func seedAnnexPolicy(t *testing.T, ctx context.Context, app *bootstrap.App, scope, subject, family, configuration string) {
	t.Helper()
	seedAnnexPolicyWithCondition(t, ctx, app, scope, subject, family, configuration, nil, 1)
}

func seedAnnexPolicyWithCondition(t *testing.T, ctx context.Context, app *bootstrap.App, scope, subject, family, configuration string, conditions json.RawMessage, priority int) model.ManagedPolicyAssignment {
	t.Helper()

	policies := app.UseCases.PolicyManagement
	definition, version := uuid.New(), uuid.New()
	maker, checker := uuid.New(), uuid.New()
	_, err := policies.CreatePolicy(ctx, policymanagementuc.DefinitionInput{
		ID: definition, Family: family, Code: "annex_" + strings.ReplaceAll(definition.String(), "-", "")[:16], Name: "Annex E2E",
	}, maker)
	require.NoError(t, err)
	v, err := policies.CreateVersion(ctx, definition, policymanagementuc.VersionInput{
		ID: version, Version: 1, Configuration: json.RawMessage(configuration), Conditions: conditions,
	}, maker)
	require.NoError(t, err)
	_, err = policies.Publish(ctx, definition, version, policymanagementuc.PublishInput{
		CommandID: uuid.New(), ExpectedRevision: v.Revision, Reason: "Isolated Annex E2E",
	}, checker)
	require.NoError(t, err)
	assignment, err := policies.Activate(ctx, policymanagementuc.AssignmentInput{
		ID: uuid.New(), Scope: scope, SubjectID: subject, VersionID: version,
		Priority: priority, ValidFrom: app.Infrastructure.Clock.Now(), Reason: "Isolated Annex E2E",
	}, checker)
	require.NoError(t, err)
	return assignment
}

func testPointCheckoutChannel(merchant model.ExternalMerchantID, observedAt time.Time) extmerchant.SalesChannelReference {
	return extmerchant.SalesChannelReference{
		ID: "synthetic-annex-channel", MerchantID: merchant, Kind: model.SocialMediaSalesChannel,
		Status: model.ActiveSalesChannel, Version: 1, ObservedAt: observedAt,
		Social: &extmerchant.SocialDestination{PlatformCode: "instagram", PlatformLabel: "اینستاگرام", AccountHandle: "bnpl-e2e"},
	}
}

type pointCheckoutMerchantFixture struct {
	extmerchant.SalesChannelReferenceClient
	reference extmerchant.SalesChannelReference
}

func (f pointCheckoutMerchantFixture) GetSalesChannel(
	_ context.Context, merchant model.ExternalMerchantID, channel model.ExternalSalesChannelID,
) (extmerchant.SalesChannelReference, error) {
	if f.reference.MerchantID != merchant || f.reference.ID != channel {
		return extmerchant.SalesChannelReference{}, fmt.Errorf("unexpected Merchant or channel in checkout fixture")
	}

	return f.reference, nil
}

type pointCheckoutFCFixture struct {
	extcheckoutpayment.Client
	read func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error)
}

func (f pointCheckoutFCFixture) ReadSettlementDestination(
	ctx context.Context, merchant model.ExternalMerchantID,
) (model.SettlementDestinationReference, error) {
	return f.read(ctx, merchant)
}
