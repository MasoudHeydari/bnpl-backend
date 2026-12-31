//go:build development && e2e

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// This focused stage test uses real onboarding HTTP and actual Gotenberg.
// It exercises the exact application advance, review, history, and point lifecycle
// operations. First-purchase verification remains a separate focused E2E.
func TestE2E_FreshMerchantMasterIssuanceUsesSealedApplication(t *testing.T) {
	db := newMerchantFreeDevelopmentDatabase(t)
	base := fakeProviderCheckoutContext(t)
	app := newFakeProviderApp(t, true)
	router := newFakeProviderEngine(t, app)
	client := onboardingHTTP{t: t, router: router}
	merchant, err := model.ParseExternalMerchantID("8ae8a0b4-377f-4731-9c25-a44a3afaf201")
	require.NoError(t, err)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	applicant := localFakeProviderActor(permission.MerchantParticipationsSubmitMerchant, permission.MerchantParticipationsReadMerchant, permission.AgreementsReadMerchant, permission.MerchantPaymentLinksManageMerchant)
	merchantCtx := permission.WithMerchantWorkspace(permission.WithAuthContext(base, applicant), permission.MerchantWorkspace{
		MerchantID: merchant, Scope: scope,
	})
	headers := onboardingWorkspaceHeaders(applicant, merchant, scope)

	// Platform template governance is independent of onboarding a merchant.
	admin := localFakeProviderActor(permission.AgreementsManageAny)
	var template struct {
		Data struct {
			ID model.AgreementTemplateID `json:"id"`
		}
	}
	client.decode(client.post("/admin/agreement-templates", onboardingCommand(admin), map[string]any{
		"code": "fresh_merchant_master", "agreement_type": "merchant_master", "name": "Fresh merchant Master",
	}, http.StatusCreated), &template)
	path := "/admin/agreement-templates/" + template.Data.ID.String()
	var version struct {
		Data struct {
			Version int `json:"version"`
		}
	}
	client.decode(client.post(path+"/versions", onboardingCommand(admin), map[string]any{
		"html_body": "<html lang=\"fa\" dir=\"rtl\"><body><h1>قرارداد اصلی پذیرنده</h1><p>{{.Party.name}}</p></body></html>",
	}, http.StatusCreated), &version)
	client.post(fmt.Sprintf("%s/versions/%d/publish", path, version.Data.Version), onboardingCommand(admin), nil, http.StatusOK)
	client.post(path+"/activate", onboardingCommand(admin), map[string]any{"version": version.Data.Version}, http.StatusOK)

	openAndSeal := func(channel string, startNew bool) agreementuc.EnsureOnboardingMasterInput {
		t.Helper()
		var draft struct {
			Data struct {
				ID       model.MerchantOnboardingDraftID `json:"id"`
				Revision int64                           `json:"revision"`
				Sealed   bool                            `json:"sealed"`
			}
		}
		const draftPath = "/merchant/onboarding/draft"
		openPath := draftPath
		if startNew {
			openPath += "?start_new=true"
		}

		client.decode(client.post(openPath, withNewCommand(headers), nil, http.StatusOK), &draft)
		require.False(t, draft.Data.Sealed)
		selection, err := json.Marshal(map[string]any{
			"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision, "sales_channel_id": channel,
		})
		require.NoError(t, err)
		client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{
			method: http.MethodPut, path: "/api/v1" + draftPath + "/sales-channel", headers: withNewCommand(headers), body: string(selection), status: http.StatusOK,
		}), &draft)
		client.decode(client.post(draftPath+"/seal", withNewCommand(headers), map[string]any{
			"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision,
		}, http.StatusOK), &draft)
		require.True(t, draft.Data.Sealed)
		return agreementuc.EnsureOnboardingMasterInput{MerchantID: merchant, DraftID: draft.Data.ID, DraftRevision: draft.Data.Revision}
	}

	first := openAndSeal("synthetic-social-channel", false)
	drafts := merchantonboardingdraftrp.New()
	initialAdvance, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, first.DraftID)
	require.NoError(t, err)
	require.Equal(t, []string{"master_issuance_pending"}, initialAdvance.PerformedStages)
	require.Equal(t, "master_consent", initialAdvance.WaitingFor)
	issued, err := app.UseCases.MerchantAgreement.EnsureOnboardingMaster(merchantCtx, drafts, first)
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, issued.Agreement.Status)
	require.Equal(t, applicant.SubjectID, issued.Agreement.CreatedBy)
	require.Nil(t, issued.Agreement.GoverningSince)
	require.Nil(t, issued.Decision)

	second := openAndSeal("synthetic-website-channel-active", true)
	reused, err := app.UseCases.MerchantAgreement.EnsureOnboardingMaster(merchantCtx, drafts, second)
	require.NoError(t, err)
	require.True(t, reused.Replayed)
	require.Equal(t, issued.Agreement.ID, reused.Agreement.ID)
	pdf := callFakePartnerCheckout(t, router, fakePartnerRequest{
		method: http.MethodGet, path: "/api/v1/merchant/agreements/" + issued.Agreement.ID.String() + "/document",
		headers: headers, status: http.StatusOK,
	})
	require.True(t, bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-")))
	require.Equal(t, issued.Agreement.DocumentSHA256, fmt.Sprintf("%x", sha256.Sum256(pdf.Body.Bytes())))
	var agreements, consents, points, links, outlets int
	err = db.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM bnpl.agreements WHERE agreement_type='merchant_master'),
		(SELECT count(*) FROM bnpl.merchant_onboarding_consents),
		(SELECT count(*) FROM bnpl.merchant_acceptance_points),
		(SELECT count(*) FROM bnpl.merchant_payment_links),
		(SELECT count(*) FROM bnpl.merchant_outlets)`).Scan(&agreements, &consents, &points, &links, &outlets)
	require.NoError(t, err)
	require.Equal(t, 1, agreements)
	require.Zero(t, consents+points+links+outlets)

	// Restart the actual application on the same isolated PostgreSQL and
	// private object storage. The new process/runtime must resume the exact
	// offered Master instead of creating another or forging consent.
	// Fault only the official external FC readiness fixture, never internal BNPL state.
	projectRoot, err := repositoryRoot()
	require.NoError(t, err)
	originalFC, err := os.ReadFile(filepath.Join(projectRoot, "configs", "fakes", "financial-core.yaml"))
	require.NoError(t, err)
	readyRule := `            response:
              ready:
                destination_id: 91b587b6-46fb-45b5-b686-79dc26ad30df
                destination_version: '1'
              observed_at: '2026-01-01T10:00:00Z'`
	unavailableRule := `            error:
              code: UNAVAILABLE
              message: Synthetic settlement readiness unavailable`
	require.Equal(t, 1, strings.Count(string(originalFC), readyRule))
	unavailableFC := filepath.Join(t.TempDir(), "fc-readiness-unavailable.yaml")
	require.NoError(t, os.WriteFile(unavailableFC, []byte(strings.Replace(string(originalFC), readyRule, unavailableRule, 1)), 0600))
	storageRoot := app.Config.Infrastructure.ObjectStorage.Filesystem.RootDir
	require.NoError(t, app.Close())
	app = newFakeProviderApp(t, true, func(cfg *config.Config) {
		cfg.Infrastructure.ObjectStorage.Filesystem.RootDir = storageRoot
		cfg.External.FinancialCore.Fake.FixturesFile = unavailableFC
	})
	router = newFakeProviderEngine(t, app)
	client = onboardingHTTP{t: t, router: router}
	afterRestart, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, first.DraftID)
	require.NoError(t, err)
	require.Empty(t, afterRestart.PerformedStages)
	require.Equal(t, "master_consent", afterRestart.WaitingFor)
	require.Equal(t, issued.Agreement.ID, afterRestart.Wizard.Master.ID)

	// Issuance is not acceptance. Automatic activation must stop until the
	// real contracting party acknowledges the exact offered document via HTTP.
	bind := func(ctx context.Context, draft agreementuc.EnsureOnboardingMasterInput) (model.MerchantAcceptancePoint, error) {
		return app.UseCases.DevelopmentOnboardingDrafts.BindOnboardingPoint(ctx,
			app.Repos.MerchantProfile, merchantacceptancepointrp.New(), app.UseCases.Agreement.RequireGoverningOnboardingMaster,
			draft.DraftID, draft.DraftRevision, nil)
	}
	_, err = bind(merchantCtx, first)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	_, err = app.UseCases.MerchantAgreement.ActivateOnboardingMaster(merchantCtx, merchant, issued.Agreement.ID, nil)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	reference, err := app.External.MerchantReferenceClient.GetMerchant(t.Context(), merchant)
	require.NoError(t, err)
	signer := localFakeProviderActor(permission.AgreementsAcceptMerchant)
	signer.SubjectID = model.SubjectID(reference.ContractingSubjectID.UUID())
	acceptPath := "/merchant/master-agreements/" + issued.Agreement.ID.String() + "/accept"
	ack := map[string]any{
		"accepted": true, "template_id": issued.Agreement.TemplateID,
		"template_version": issued.Agreement.TemplateVersion, "document_sha256": issued.Agreement.DocumentSHA256,
	}
	client.post(acceptPath, withNewCommand(onboardingWorkspaceHeaders(signer, merchant, scope)), ack, http.StatusOK)
	activated, err := app.UseCases.MerchantAgreement.ActivateOnboardingMaster(merchantCtx, merchant, issued.Agreement.ID, nil)
	require.NoError(t, err)
	require.Equal(t, model.ActiveAgreementStatus, activated.Agreement.Status)
	require.NotNil(t, activated.Agreement.GoverningSince)
	require.NotNil(t, activated.Decision)
	require.Equal(t, model.SystemDecisionActorType, activated.Decision.ActorType)
	require.NotNil(t, activated.Decision.ActorID)
	var masterConsentActor uuid.UUID
	require.NoError(t, db.QueryRow(t.Context(), `SELECT actor_subject_id FROM bnpl.merchant_onboarding_consents WHERE agreement_id=$1`, issued.Agreement.ID).Scan(&masterConsentActor))
	require.Equal(t, signer.SubjectID.UUID(), masterConsentActor)
	require.Equal(t, masterConsentActor, *activated.Decision.ActorID)
	require.NotEqual(t, applicant.SubjectID.UUID(), *activated.Decision.ActorID)
	resumed, err := app.UseCases.MerchantAgreement.ActivateOnboardingMaster(merchantCtx, merchant, issued.Agreement.ID, nil)
	require.NoError(t, err)
	require.True(t, resumed.Replayed)
	require.Equal(t, activated.Agreement.ID, resumed.Agreement.ID)
	err = db.QueryRow(t.Context(), `SELECT count(*) FROM bnpl.merchant_onboarding_consents WHERE agreement_id=$1`, issued.Agreement.ID).Scan(&consents)
	require.NoError(t, err)
	require.Equal(t, 1, consents)
	firstPointAdvance, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, first.DraftID)
	require.NoError(t, err)
	require.Equal(t, []string{"acceptance_point_pending"}, firstPointAdvance.PerformedStages)
	require.Equal(t, "no_eligible_plan", firstPointAdvance.WaitingFor)
	require.Empty(t, firstPointAdvance.AvailablePlans)
	require.Nil(t, firstPointAdvance.Wizard.Review, "absent commercial policy is not a provider failure")
	require.Contains(t, firstPointAdvance.Wizard.Blockers, merchantparticipationuc.StatusBlocker{Code: "POINT_NO_ELIGIBLE_PLAN"})
	firstPoint, err := bind(merchantCtx, first)
	require.NoError(t, err)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, firstPoint.Status)
	replayPoint, err := bind(merchantCtx, first)
	require.NoError(t, err)
	require.Equal(t, firstPoint.ID, replayPoint.ID)
	anotherApplicant := localFakeProviderActor(permission.MerchantParticipationsSubmitMerchant)
	anotherContext := permission.WithMerchantWorkspace(permission.WithAuthContext(base, anotherApplicant), permission.MerchantWorkspace{MerchantID: merchant, Scope: scope})
	existingPoint, err := bind(anotherContext, first)
	require.NoError(t, err)
	require.Equal(t, firstPoint.ID, existingPoint.ID)
	secondPointAdvance, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, second.DraftID)
	require.NoError(t, err)
	require.Equal(t, []string{"acceptance_point_pending"}, secondPointAdvance.PerformedStages)
	require.Equal(t, "no_eligible_plan", secondPointAdvance.WaitingFor)
	require.Empty(t, secondPointAdvance.AvailablePlans)
	require.Nil(t, secondPointAdvance.Wizard.Review, "absent commercial policy is not a provider failure")
	require.Contains(t, secondPointAdvance.Wizard.Blockers, merchantparticipationuc.StatusBlocker{Code: "POINT_NO_ELIGIBLE_PLAN"})
	secondPoint, err := bind(merchantCtx, second)
	require.NoError(t, err)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, secondPoint.Status)
	require.NotEqual(t, firstPoint.ID, secondPoint.ID)
	err = db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM bnpl.merchant_acceptance_points), (SELECT count(*) FROM bnpl.merchant_payment_links), (SELECT count(*) FROM bnpl.merchant_outlets)`).Scan(&points, &links, &outlets)
	require.NoError(t, err)
	require.Equal(t, 2, points)
	require.Zero(t, links+outlets)

	// Platform policies are created by the real policy governance path.
	// The application selects the only requestable eligible plan automatically.
	var plan model.FinancingPlanID
	var planVersion model.FinancingPlanVersionID
	err = db.QueryRow(t.Context(), `SELECT p.id,v.id FROM bnpl.financing_plans p JOIN bnpl.financing_plan_versions v ON v.plan_id=p.id AND v.version=p.current_version WHERE p.status='active' AND v.published_at IS NOT NULL AND p.code='pay_in_4_upfront'`).Scan(&plan, &planVersion)
	require.NoError(t, err)
	var annexTemplate struct {
		Data struct {
			ID model.AgreementTemplateID `json:"id"`
		}
	}
	client.decode(client.post("/admin/agreement-templates", onboardingCommand(admin), map[string]any{"code": "fresh_merchant_annex", "agreement_type": "acceptance_point_commercial_annex", "name": "Fresh point Annex"}, http.StatusCreated), &annexTemplate)
	annexPath := "/admin/agreement-templates/" + annexTemplate.Data.ID.String()
	client.decode(client.post(annexPath+"/versions", onboardingCommand(admin), map[string]any{"html_body": "<html lang=\"fa\" dir=\"rtl\"><body><h1>پیوست تجاری نقطه پذیرش</h1><p>{{.Party.name}}</p></body></html>"}, http.StatusCreated), &version)
	client.post(fmt.Sprintf("%s/versions/%d/publish", annexPath, version.Data.Version), onboardingCommand(admin), nil, http.StatusOK)
	client.post(annexPath+"/activate", onboardingCommand(admin), map[string]any{"version": version.Data.Version}, http.StatusOK)
	sources := agreementuc.PointAnnexDraftSources{Points: merchantacceptancepointrp.New(), Plans: app.Repos.FinancingPlan, Policies: app.UseCases.DevelopmentPointAnnexPolicies}
	annexInput := func(point model.MerchantAcceptancePoint) agreementuc.EnsureOnboardingAnnexInput {
		return agreementuc.EnsureOnboardingAnnexInput{MerchantID: merchant, Scope: model.PointEligibilityScope{MerchantProfileID: point.MerchantProfileID, AcceptancePointID: point.ID, PlanID: plan, PlanVersionID: planVersion}, MasterID: activated.Agreement.ID, ApprovalRevision: 1}
	}
	_, err = app.UseCases.MerchantAgreement.EnsureOnboardingAnnex(merchantCtx, sources, annexInput(firstPoint))
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	seedAnnexProvisioningPolicy(t, base, app)
	for i, point := range []model.MerchantAcceptancePoint{firstPoint, secondPoint} {
		seedAnnexPointPolicy(t, base, app, point.ID, merchantcommission.FamilyCode, fmt.Sprintf(`{"default_rate_bps":%d,"channel_rates":{},"currency":"IRR"}`, 123+i*20))
		seedAnnexPointPolicy(t, base, app, point.ID, merchantsettlement.FamilyCode, `{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`)
	}
	firstAnnexAdvance, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, first.DraftID)
	require.NoError(t, err)
	require.Equal(t, []string{"eligibility_pending", "annex_issuance_pending"}, firstAnnexAdvance.PerformedStages)
	require.Equal(t, "annex_consent", firstAnnexAdvance.WaitingFor)
	firstAnnex, err := app.UseCases.MerchantAgreement.EnsureOnboardingAnnex(merchantCtx, sources, annexInput(firstPoint))
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, firstAnnex.Agreement.Status)
	require.Equal(t, &firstPoint.ID, firstAnnex.Agreement.AcceptancePointID)
	require.Nil(t, firstAnnex.Decision)
	otherReplay, err := app.UseCases.MerchantAgreement.EnsureOnboardingAnnex(anotherContext, sources, annexInput(firstPoint))
	require.NoError(t, err)
	require.Equal(t, firstAnnex.Agreement.ID, otherReplay.Agreement.ID)
	secondAnnexAdvance, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, second.DraftID)
	require.NoError(t, err)
	require.Equal(t, []string{"eligibility_pending", "annex_issuance_pending"}, secondAnnexAdvance.PerformedStages)
	require.Equal(t, "annex_consent", secondAnnexAdvance.WaitingFor)
	secondAnnex, err := app.UseCases.MerchantAgreement.EnsureOnboardingAnnex(merchantCtx, sources, annexInput(secondPoint))
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, secondAnnex.Agreement.Status)
	require.NotEqual(t, firstAnnex.Agreement.ID, secondAnnex.Agreement.ID)
	require.Equal(t, &secondPoint.ID, secondAnnex.Agreement.AcceptancePointID)
	require.Equal(t, &activated.Agreement.ID, firstAnnex.Agreement.MasterAgreementID)
	require.Equal(t, &activated.Agreement.ID, secondAnnex.Agreement.MasterAgreementID)
	for _, annex := range []model.Agreement{firstAnnex.Agreement, secondAnnex.Agreement} {
		pdf := callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/merchant/agreements/" + annex.ID.String() + "/document", headers: headers, status: http.StatusOK})
		require.True(t, bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-")))
		require.Equal(t, annex.DocumentSHA256, fmt.Sprintf("%x", sha256.Sum256(pdf.Body.Bytes())))
	}
	err = db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM bnpl.agreements WHERE agreement_type='acceptance_point_commercial_annex'),(SELECT count(*) FROM bnpl.merchant_onboarding_consents),(SELECT count(*) FROM bnpl.merchant_payment_links)`).Scan(&agreements, &consents, &links)
	require.NoError(t, err)
	require.Equal(t, 2, agreements)
	require.Equal(t, 1, consents)
	require.Zero(t, links)
	var firstTerms, secondTerms model.MerchantAgreementTerms
	require.NoError(t, json.Unmarshal(firstAnnex.Agreement.TermsSnapshot, &firstTerms))
	require.NoError(t, json.Unmarshal(secondAnnex.Agreement.TermsSnapshot, &secondTerms))
	require.Equal(t, model.RateBPS(123), firstTerms.Rows[0].CommissionAtIssueBPS)
	require.Equal(t, model.RateBPS(143), secondTerms.Rows[0].CommissionAtIssueBPS)
	_, err = app.UseCases.MerchantAgreement.ActivateOnboardingAnnex(merchantCtx, sources, merchant, firstAnnex.Agreement.ID, nil)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	firstAnnexAck := map[string]any{"accepted": true, "template_id": firstAnnex.Agreement.TemplateID, "template_version": firstAnnex.Agreement.TemplateVersion, "document_sha256": firstAnnex.Agreement.DocumentSHA256}
	client.post("/merchant/acceptance-point-annexes/"+firstAnnex.Agreement.ID.String()+"/accept", withNewCommand(onboardingWorkspaceHeaders(signer, merchant, scope)), firstAnnexAck, http.StatusOK)
	// Negative database invariant checks. Neither SQL operation may succeed;
	// each test transaction rolls back. Actual activation still uses the real
	// Application command below, never an update constructed by the test.
	for _, wrongProof := range []bool{false, true} {
		tx, err := db.Begin(t.Context())
		require.NoError(t, err)
		func() {
			defer func() { _ = tx.Rollback(t.Context()) }()
			now := time.Now().UTC().Truncate(time.Microsecond)
			decisionID, activationID := uuid.New(), uuid.New()
			key := "agreement:agreement.point_annex.auto_activate.v1:" + firstAnnex.Agreement.ID.String() + ":" + activationID.String()
			_, err := tx.Exec(t.Context(), `INSERT INTO bnpl.decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,actor_id,decided_at,idempotency_key,idempotency_fingerprint) VALUES ($1,'eligibility','agreement',$2,'approved',ARRAY['AGREEMENT_ACTIVATED'],'agreement','v1','IR','system',$3,$4,$5,'sha256:'||repeat('a',64))`, decisionID, firstAnnex.Agreement.ID, applicant.SubjectID, now, key)
			require.NoError(t, err)
			if wrongProof {
				var reservationID, consentID uuid.UUID
				var evidence []byte
				err = tx.QueryRow(t.Context(), `SELECT command_id,result FROM bnpl.admin_command_receipts WHERE operation='agreement.point_annex.auto_reservation_evidence.v1' AND result->>'agreement_id'=$1`, firstAnnex.Agreement.ID.String()).Scan(&reservationID, &evidence)
				require.NoError(t, err)
				err = tx.QueryRow(t.Context(), `SELECT command_id FROM bnpl.merchant_onboarding_consents WHERE agreement_id=$1`, firstAnnex.Agreement.ID).Scan(&consentID)
				require.NoError(t, err)
				payload, err := json.Marshal(map[string]any{"reservation": json.RawMessage(evidence), "reservation_receipt_id": reservationID, "decision_id": decisionID, "consent_command_id": consentID, "activation_command_id": activationID, "document_sha256": secondAnnex.Agreement.DocumentSHA256, "actor_subject_id": applicant.SubjectID, "tenant_id": applicant.TenantID, "context_id": applicant.ContextID, "merchant_version": 1})
				require.NoError(t, err)
				_, err = tx.Exec(t.Context(), `INSERT INTO bnpl.admin_command_receipts(command_id,operation,fingerprint,result) VALUES($1,'agreement.point_annex.auto_policy_authorization.v1',repeat('a',64),$2)`, decisionID, payload)
				require.NoError(t, err)
			}
			_, err = tx.Exec(t.Context(), `UPDATE bnpl.agreements SET status='active',governing_since=$2,updated_at=$2,last_decision_id=$3 WHERE id=$1`, firstAnnex.Agreement.ID, now, decisionID)
			require.ErrorContains(t, err, "V1 activation requires verified consent and an independent decision")
		}()
	}
	firstActive, err := app.UseCases.MerchantAgreement.ActivateOnboardingAnnex(merchantCtx, sources, merchant, firstAnnex.Agreement.ID, nil)
	require.NoError(t, err)
	require.Equal(t, model.ActiveAgreementStatus, firstActive.Agreement.Status)
	require.NotNil(t, firstActive.Decision)
	require.Equal(t, model.SystemDecisionActorType, firstActive.Decision.ActorType)
	require.NotNil(t, firstActive.Decision.ActorID)
	var annexConsentActor uuid.UUID
	require.NoError(t, db.QueryRow(t.Context(), `SELECT actor_subject_id FROM bnpl.merchant_onboarding_consents WHERE agreement_id=$1`, firstAnnex.Agreement.ID).Scan(&annexConsentActor))
	require.Equal(t, signer.SubjectID.UUID(), annexConsentActor)
	require.Equal(t, annexConsentActor, *firstActive.Decision.ActorID)
	require.NotEqual(t, applicant.SubjectID.UUID(), *firstActive.Decision.ActorID)
	var sibling model.AgreementStatus
	err = db.QueryRow(t.Context(), `SELECT status FROM bnpl.agreements WHERE id=$1`, secondAnnex.Agreement.ID).Scan(&sibling)
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, sibling)
	repeated, err := app.UseCases.MerchantAgreement.ActivateOnboardingAnnex(merchantCtx, sources, merchant, firstAnnex.Agreement.ID, nil)
	require.NoError(t, err)
	require.True(t, repeated.Replayed)
	require.Equal(t, firstActive.Agreement.ID, repeated.Agreement.ID)
	_, err = app.AdvanceMerchantOnboardingApplication(merchantCtx, first.DraftID)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable) || cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	var premature int
	err = db.QueryRow(t.Context(), `SELECT count(*) FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1 AND to_status='active'`, firstPoint.ID).Scan(&premature)
	require.NoError(t, err)
	require.Zero(t, premature)
	readReview := func(id model.MerchantOnboardingDraftID) merchantparticipationuc.OnboardingReviewSummary {
		t.Helper()
		response := callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/merchant/onboarding/status?draft_id=" + id.String(), headers: headers, status: http.StatusOK})
		require.NotContains(t, response.Body.String(), "admin_review")
		var state struct {
			Data struct {
				Review *merchantparticipationuc.OnboardingReviewSummary `json:"application_review"`
			}
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &state))
		require.NotNil(t, state.Data.Review)
		return *state.Data.Review
	}
	failure := readReview(first.DraftID)
	require.Equal(t, model.RetryableOnboardingReviewStatus, failure.Status)
	require.Equal(t, "point_activation_pending", failure.Stage)
	require.EqualValues(t, 1, failure.Revision, "the first genuine provider exception is at Point activation")
	reviewActor := localFakeProviderActor(permission.MerchantParticipationsManageAny, permission.MerchantParticipationsReadAny)
	reviewPath := func(draft model.MerchantOnboardingDraftID) string {
		return "/admin/merchant/onboarding/applications/" + draft.String() + "/review"
	}
	reviewBody := func(revision int64, action, reason string) map[string]any {
		return map[string]any{"external_merchant_id": merchant, "expected_review_revision": revision, "action": action, "reason": reason}
	}
	review := func(draft model.MerchantOnboardingDraftID, command map[string]string, body map[string]any, status int) model.OnboardingApplicationReview {
		response := client.post(reviewPath(draft), command, body, status)
		if status != http.StatusOK {
			return model.OnboardingApplicationReview{}
		}
		var result struct {
			Data model.OnboardingApplicationReview `json:"data"`
		}
		client.decode(response, &result)
		return result.Data
	}
	approveRetry := reviewBody(failure.Revision, "retry", "restore synthetic readiness dependency")
	command := onboardingCommand(reviewActor)
	review(first.DraftID, withNewCommand(headers), approveRetry, http.StatusForbidden)
	approvedReview := review(first.DraftID, command, approveRetry, http.StatusOK)
	require.Equal(t, model.ApprovedRetryOnboardingReviewStatus, approvedReview.Status)
	require.Equal(t, reviewActor.SubjectID, approvedReview.Actor)
	exactReplay := review(first.DraftID, command, approveRetry, http.StatusOK)
	require.Equal(t, approvedReview, exactReplay)
	review(first.DraftID, onboardingCommand(reviewActor), approveRetry, http.StatusConflict)
	// The sibling receives its own provider exception; rejecting only that
	// exact application must fence further automatic activation without
	// altering the first application's approved retry or governing Master.
	client.post("/merchant/acceptance-point-annexes/"+secondAnnex.Agreement.ID.String()+"/accept", withNewCommand(onboardingWorkspaceHeaders(signer, merchant, scope)), map[string]any{"accepted": true, "template_id": secondAnnex.Agreement.TemplateID, "template_version": secondAnnex.Agreement.TemplateVersion, "document_sha256": secondAnnex.Agreement.DocumentSHA256}, http.StatusOK)
	_, err = app.AdvanceMerchantOnboardingApplication(merchantCtx, second.DraftID)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable) || cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	siblingFailure := readReview(second.DraftID)
	require.Equal(t, model.RetryableOnboardingReviewStatus, siblingFailure.Status)

	require.Equal(t, model.ApprovedRetryOnboardingReviewStatus, readReview(first.DraftID).Status)

	// Recover using the official healthy fake fixture; retain same DB and PDF store.
	require.NoError(t, app.Close())
	app = newFakeProviderApp(t, true, func(cfg *config.Config) { cfg.Infrastructure.ObjectStorage.Filesystem.RootDir = storageRoot })
	router = newFakeProviderEngine(t, app)
	client = onboardingHTTP{t: t, router: router}
	pointActivated, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, first.DraftID)
	require.NoError(t, err)
	require.Equal(t, []string{"point_activation_pending"}, pointActivated.PerformedStages)
	require.Equal(t, "complete", pointActivated.WaitingFor)
	require.True(t, pointActivated.Wizard.OnboardingComplete)
	require.NotContains(t, pointActivated.Wizard.CompletedStages, "payment_link_published")
	require.Equal(t, model.ResolvedOnboardingReviewStatus, readReview(first.DraftID).Status)
	// Reject the sibling while a real application activation has released its
	// preflight transaction and is waiting on the external FC fake. The final
	// local transaction must see the review fence, not stale provider evidence.
	originalFCClient := app.External.CheckoutPaymentClient
	readiness, ok := originalFCClient.(interface {
		ReadSettlementDestination(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error)
	})
	require.True(t, ok)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var releaseOnce sync.Once
	releaseReadiness := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseReadiness()
	app.External.CheckoutPaymentClient = pointCheckoutFCFixture{Client: originalFCClient, read: func(ctx context.Context, id model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
		close(entered)
		select {
		case <-release:
			return readiness.ReadSettlementDestination(ctx, id)
		case <-ctx.Done():
			return model.SettlementDestinationReference{}, ctx.Err()
		}
	}}
	go func() { _, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, second.DraftID); done <- err }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("point activation did not reach external readiness fence")
	}
	rejected := review(second.DraftID, onboardingCommand(reviewActor), reviewBody(siblingFailure.Revision, "reject", "synthetic exception review: refuse only second application"), http.StatusOK)
	require.Equal(t, model.RejectedOnboardingReviewStatus, rejected.Status)
	releaseReadiness()
	select {
	case err := <-done:
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("stale activation did not finish")
	}
	app.External.CheckoutPaymentClient = originalFCClient
	historyPath := "/api/v1/admin/merchant/onboarding/applications/" + second.DraftID.String() + "/reviews?external_merchant_id=" + merchant.String() + "&limit=1"
	callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: historyPath, headers: headers, status: http.StatusForbidden})
	readHistory := func(path string) merchantparticipationuc.AdminOnboardingReviewHistoryOutput {
		response := callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: path, headers: onboardingHeaders(reviewActor), status: http.StatusOK})
		var result struct {
			Data struct {
				Events             []model.OnboardingApplicationReview `json:"events"`
				NextBeforeRevision *int64                              `json:"next_before_revision"`
			} `json:"data"`
		}
		client.decode(response, &result)
		return merchantparticipationuc.AdminOnboardingReviewHistoryOutput{Events: result.Data.Events, NextBeforeRevision: result.Data.NextBeforeRevision}
	}
	history := readHistory(historyPath)
	require.Len(t, history.Events, 1)
	require.NotNil(t, history.NextBeforeRevision)
	require.Equal(t, rejected, history.Events[0])
	require.Equal(t, reviewActor.SubjectID, history.Events[0].Actor)
	history = readHistory(fmt.Sprintf("%s&before_revision=%d", historyPath, *history.NextBeforeRevision))
	require.Len(t, history.Events, 1)
	require.Equal(t, model.RetryableOnboardingReviewStatus, history.Events[0].Status)
	require.Equal(t, "point_activation_pending", history.Events[0].Stage)
	require.Equal(t, siblingFailure.Revision, history.Events[0].Revision)
	require.EqualValues(t, 1, history.Events[0].Revision)
	require.Nil(t, history.NextBeforeRevision, "no provider exception must be recorded before activation")

	queuePath := "/api/v1/admin/merchant/onboarding/applications?external_merchant_id=" + merchant.String() + "&status=rejected&limit=100"
	callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: queuePath, headers: headers, status: http.StatusForbidden})
	queue := callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: queuePath, headers: onboardingHeaders(reviewActor), status: http.StatusOK})
	var queueResult struct {
		Data []struct {
			DraftID model.MerchantOnboardingDraftID `json:"draft_id"`
			Status  string                          `json:"status"`
		} `json:"data"`
	}
	client.decode(queue, &queueResult)
	require.Len(t, queueResult.Data, 1)
	require.Equal(t, second.DraftID, queueResult.Data[0].DraftID)
	require.Equal(t, "rejected", queueResult.Data[0].Status)

	require.Equal(t, model.RejectedOnboardingReviewStatus, readReview(second.DraftID).Status)

	siblingWait, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, second.DraftID)
	require.NoError(t, err)
	require.Equal(t, "rejected", siblingWait.WaitingFor)
	require.Empty(t, siblingWait.PerformedStages)
	// Existing direct activation cannot bypass the rejected exact bound
	// application either. This must fail even with healthy FC and accepted Annex.
	_, err = app.AutoActivateMerchantPoint(merchantCtx, merchantparticipationuc.AutoActivatePointInput{CommandID: uuid.New(), PointID: secondPoint.ID, ExpectedRevision: 0, Auth: applicant, SelectedPlans: []model.PointActivationPlanSelection{{PlanID: plan, PlanVersionID: planVersion}}})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	firstState, secondState := model.MerchantAcceptancePointStatus(""), model.MerchantAcceptancePointStatus("")
	err = db.QueryRow(t.Context(), `SELECT (SELECT to_status FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1 ORDER BY revision DESC LIMIT 1),COALESCE((SELECT to_status FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$2 ORDER BY revision DESC LIMIT 1),'pending_readiness')`, firstPoint.ID, secondPoint.ID).Scan(&firstState, &secondState)
	require.NoError(t, err)
	require.Equal(t, model.ActiveAcceptancePointStatus, firstState)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, secondState)
	replayAdvance, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, first.DraftID)
	require.NoError(t, err)
	require.Empty(t, replayAdvance.PerformedStages)
	require.Equal(t, "complete", replayAdvance.WaitingFor)
	// Existing merchant API publishes the explicit link; the orchestrator
	// never publishes or creates a purchase on the merchant's behalf.
	require.True(t, replayAdvance.Wizard.CanIssuePaymentLink)
	client.post("/merchant/payment-links", withNewCommand(headers), map[string]any{"point_id": firstPoint.ID, "expected_activation_revision": 1}, http.StatusCreated)
	complete, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, first.DraftID)
	require.NoError(t, err)
	require.Equal(t, "complete", complete.WaitingFor)
	require.True(t, complete.Wizard.OnboardingComplete)
	stillWaiting, err := app.AdvanceMerchantOnboardingApplication(merchantCtx, second.DraftID)
	require.NoError(t, err)
	require.Equal(t, "rejected", stillWaiting.WaitingFor)
	var linkCount, contractCount int
	err = db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM bnpl.merchant_payment_links WHERE merchant_acceptance_point_id=$1),(SELECT count(*) FROM bnpl.contracts)`, firstPoint.ID).Scan(&linkCount, &contractCount)
	require.NoError(t, err)
	require.Equal(t, 1, linkCount)
	require.Zero(t, contractCount)
	verifyFreshPointLifecycle(t, merchantCtx, app, client, headers, applicant, first.DraftID, second.DraftID, firstPoint.ID, plan, planVersion)

}
