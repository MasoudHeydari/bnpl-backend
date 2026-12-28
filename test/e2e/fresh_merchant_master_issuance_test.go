//go:build development && e2e

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// This focused stage test uses real onboarding HTTP and actual Gotenberg.
// EnsureOnboardingMaster is the internal progression step until the unified
// application advance transport is wired. It is not a full purchase E2E.
func TestE2E_FreshMerchantMasterIssuanceUsesSealedApplication(t *testing.T) {
	db := newMerchantFreeDevelopmentDatabase(t)
	base := fakeProviderCheckoutContext(t)
	app := newFakeProviderApp(t, true)
	router := newFakeProviderEngine(t, app)
	client := onboardingHTTP{t: t, router: router}
	merchant, err := model.ParseExternalMerchantID("8ae8a0b4-377f-4731-9c25-a44a3afaf201")
	require.NoError(t, err)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	applicant := localFakeProviderActor(permission.MerchantParticipationsSubmitMerchant, permission.AgreementsReadMerchant)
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
	client.decode(client.post("/admin/agreementtemplates", onboardingCommand(admin), map[string]any{
		"code": "fresh_merchant_master", "agreement_type": "merchant_master", "name": "Fresh merchant Master",
	}, http.StatusCreated), &template)
	path := "/admin/agreementtemplates/" + template.Data.ID.String()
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
		const draftPath = "/merchant/onboarding-draft"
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
			method: http.MethodPut, path: "/api/v1" + draftPath + "/channel", headers: withNewCommand(headers), body: string(selection), status: http.StatusOK,
		}), &draft)
		client.decode(client.post(draftPath+"/seal", withNewCommand(headers), map[string]any{
			"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision,
		}, http.StatusOK), &draft)
		require.True(t, draft.Data.Sealed)
		return agreementuc.EnsureOnboardingMasterInput{MerchantID: merchant, DraftID: draft.Data.ID, DraftRevision: draft.Data.Revision}
	}

	first := openAndSeal("synthetic-social-channel", false)
	drafts := merchantonboardingdraftrp.New()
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

	// Issuance is not acceptance. Automatic activation must stop until the
	// real contracting party acknowledges the exact offered document via HTTP.
	bind := func(ctx context.Context, draft agreementuc.EnsureOnboardingMasterInput) (model.MerchantAcceptancePoint, error) {
		return app.UseCases.DevelopmentOnboardingDrafts.BindOnboardingPoint(ctx,
			app.Repos.MerchantProfile, merchantacceptancepointrp.New(), app.UseCases.Agreement.RequireGoverningOnboardingMaster,
			draft.DraftID, draft.DraftRevision)
	}
	_, err = bind(merchantCtx, first)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	_, err = app.UseCases.MerchantAgreement.ActivateOnboardingMaster(merchantCtx, merchant, issued.Agreement.ID)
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
	activated, err := app.UseCases.MerchantAgreement.ActivateOnboardingMaster(merchantCtx, merchant, issued.Agreement.ID)
	require.NoError(t, err)
	require.Equal(t, model.ActiveAgreementStatus, activated.Agreement.Status)
	require.NotNil(t, activated.Agreement.GoverningSince)
	require.NotNil(t, activated.Decision)
	require.Equal(t, model.SystemDecisionActorType, activated.Decision.ActorType)
	require.NotNil(t, activated.Decision.ActorID)
	require.Equal(t, applicant.SubjectID.UUID(), *activated.Decision.ActorID)
	resumed, err := app.UseCases.MerchantAgreement.ActivateOnboardingMaster(merchantCtx, merchant, issued.Agreement.ID)
	require.NoError(t, err)
	require.True(t, resumed.Replayed)
	require.Equal(t, activated.Agreement.ID, resumed.Agreement.ID)
	err = db.QueryRow(t.Context(), `SELECT count(*) FROM bnpl.merchant_onboarding_consents WHERE agreement_id=$1`, issued.Agreement.ID).Scan(&consents)
	require.NoError(t, err)
	require.Equal(t, 1, consents)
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
	secondPoint, err := bind(merchantCtx, second)
	require.NoError(t, err)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, secondPoint.Status)
	require.NotEqual(t, firstPoint.ID, secondPoint.ID)
	err = db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM bnpl.merchant_acceptance_points), (SELECT count(*) FROM bnpl.merchant_payment_links), (SELECT count(*) FROM bnpl.merchant_outlets)`).Scan(&points, &links, &outlets)
	require.NoError(t, err)
	require.Equal(t, 2, points)
	require.Zero(t, links+outlets)

	// Stage test: use the existing explicit operator approval and platform
	// policy governance while automatic eligibility authority is unresolved.
	// Annex issuance itself uses the actual merchant-scoped progression step.
	var plan model.FinancingPlanID
	var planVersion model.FinancingPlanVersionID
	err = db.QueryRow(t.Context(), `SELECT p.id,v.id FROM bnpl.financing_plans p JOIN bnpl.financing_plan_versions v ON v.plan_id=p.id AND v.version=p.current_version WHERE p.status='active' AND v.published_at IS NOT NULL ORDER BY p.code LIMIT 1`).Scan(&plan, &planVersion)
	require.NoError(t, err)
	var annexTemplate struct {
		Data struct {
			ID model.AgreementTemplateID `json:"id"`
		}
	}
	client.decode(client.post("/admin/agreementtemplates", onboardingCommand(admin), map[string]any{"code": "fresh_merchant_annex", "agreement_type": "acceptance_point_commercial_annex", "name": "Fresh point Annex"}, http.StatusCreated), &annexTemplate)
	annexPath := "/admin/agreementtemplates/" + annexTemplate.Data.ID.String()
	client.decode(client.post(annexPath+"/versions", onboardingCommand(admin), map[string]any{"html_body": "<html lang=\"fa\" dir=\"rtl\"><body><h1>پیوست تجاری نقطه پذیرش</h1><p>{{.Party.name}}</p></body></html>"}, http.StatusCreated), &version)
	client.post(fmt.Sprintf("%s/versions/%d/publish", annexPath, version.Data.Version), onboardingCommand(admin), nil, http.StatusOK)
	client.post(annexPath+"/activate", onboardingCommand(admin), map[string]any{"version": version.Data.Version}, http.StatusOK)
	sources := agreementuc.PointAnnexDraftSources{Points: merchantacceptancepointrp.New(), Plans: app.Repos.FinancingPlan, Policies: app.UseCases.DevelopmentPointAnnexPolicies}
	annexInput := func(point model.MerchantAcceptancePoint) agreementuc.EnsureOnboardingAnnexInput {
		return agreementuc.EnsureOnboardingAnnexInput{MerchantID: merchant, Scope: model.PointEligibilityScope{MerchantProfileID: point.MerchantProfileID, AcceptancePointID: point.ID, PlanID: plan, PlanVersionID: planVersion}, MasterID: activated.Agreement.ID, ApprovalRevision: 1}
	}
	_, err = app.UseCases.MerchantAgreement.EnsureOnboardingAnnex(merchantCtx, sources, annexInput(firstPoint))
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	grant := localFakeProviderActor(permission.MerchantFinancingEligibilitiesManageAny, permission.MerchantPurchaseChannelEligibilitiesManageAny)
	for i, point := range []model.MerchantAcceptancePoint{firstPoint, secondPoint} {
		client.post("/admin/merchant/onboarding-points/eligibility", onboardingCommand(grant), map[string]any{"merchant_id": merchant, "point_id": point.ID, "plan_id": plan, "plan_version_id": planVersion, "status": "approved"}, http.StatusOK)
		seedAnnexPointPolicy(t, base, app, point.ID, merchantcommission.FamilyCode, fmt.Sprintf(`{"default_rate_bps":%d,"channel_rates":{},"currency":"IRR"}`, 123+i*20))
		seedAnnexPointPolicy(t, base, app, point.ID, merchantsettlement.FamilyCode, `{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`)
	}
	firstAnnex, err := app.UseCases.MerchantAgreement.EnsureOnboardingAnnex(merchantCtx, sources, annexInput(firstPoint))
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, firstAnnex.Agreement.Status)
	require.Equal(t, &firstPoint.ID, firstAnnex.Agreement.AcceptancePointID)
	require.Nil(t, firstAnnex.Decision)
	otherReplay, err := app.UseCases.MerchantAgreement.EnsureOnboardingAnnex(anotherContext, sources, annexInput(firstPoint))
	require.NoError(t, err)
	require.Equal(t, firstAnnex.Agreement.ID, otherReplay.Agreement.ID)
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
	_, err = app.UseCases.MerchantAgreement.ActivateOnboardingAnnex(merchantCtx, sources, merchant, firstAnnex.Agreement.ID)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	firstAnnexAck := map[string]any{"accepted": true, "template_id": firstAnnex.Agreement.TemplateID, "template_version": firstAnnex.Agreement.TemplateVersion, "document_sha256": firstAnnex.Agreement.DocumentSHA256}
	client.post("/merchant/point-annexes/"+firstAnnex.Agreement.ID.String()+"/accept", withNewCommand(onboardingWorkspaceHeaders(signer, merchant, scope)), firstAnnexAck, http.StatusOK)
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
	firstActive, err := app.UseCases.MerchantAgreement.ActivateOnboardingAnnex(merchantCtx, sources, merchant, firstAnnex.Agreement.ID)
	require.NoError(t, err)
	require.Equal(t, model.ActiveAgreementStatus, firstActive.Agreement.Status)
	require.NotNil(t, firstActive.Decision)
	require.Equal(t, model.SystemDecisionActorType, firstActive.Decision.ActorType)
	require.Equal(t, applicant.SubjectID.UUID(), *firstActive.Decision.ActorID)
	var sibling model.AgreementStatus
	err = db.QueryRow(t.Context(), `SELECT status FROM bnpl.agreements WHERE id=$1`, secondAnnex.Agreement.ID).Scan(&sibling)
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, sibling)
	repeated, err := app.UseCases.MerchantAgreement.ActivateOnboardingAnnex(merchantCtx, sources, merchant, firstAnnex.Agreement.ID)
	require.NoError(t, err)
	require.True(t, repeated.Replayed)
	require.Equal(t, firstActive.Agreement.ID, repeated.Agreement.ID)
}
