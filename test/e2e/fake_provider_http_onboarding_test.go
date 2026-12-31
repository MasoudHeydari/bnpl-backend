//go:build e2e && development

package e2e_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/agreementrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantparticipationrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	settlementpolicy "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

func TestE2E_FakeProviderMerchantOnboardingThroughHTTP(t *testing.T) {
	db := newMerchantFreeDevelopmentDatabase(t)
	ctx := fakeProviderCheckoutContext(t)
	merchant, err := model.ParseExternalMerchantID("11111111-1111-4111-8111-111111111111")
	require.NoError(t, err)
	outlet, err := model.ParseExternalOutletID("33333333-3333-4333-8333-333333333333")
	require.NoError(t, err)
	var existing int
	err = db.QueryRow(ctx, "SELECT count(*) FROM bnpl.merchant_profiles WHERE external_merchant_id = $1", merchant).Scan(&existing)
	require.NoError(t, err)
	require.Zero(t, existing)

	app := newFakeProviderApp(t, true)
	engine := newFakeProviderEngine(t, app)
	onboarded, _, checker := onboardMerchantViaHTTP(t, app, engine, merchant, outlet, nil)
	profile, agreement := onboarded.profile, onboarded.agreement
	merchantHeaders := onboardingWorkspaceHeaders(onboarded.manager, onboarded.merchant, onboarded.scope)
	client := onboardingHTTP{t: t, router: engine}
	client.eligibilities(profile, merchantHeaders, checker)

	const statusPath = "/merchant/participation/status"
	missingTerms := client.readStatus(statusPath, merchantHeaders)
	require.True(t, missingTerms.Data.Agreement.Effective)
	require.False(t, missingTerms.Data.Readiness.LocalReady)
	require.False(t, missingTerms.Data.Readiness.CommercialTermsReady)
	require.Contains(t, missingTerms.Data.Blockers, "MERCHANT_COMMERCIAL_TERMS_REQUIRED")
	beforeApproval := client.readStatus(statusPath, merchantHeaders)
	require.Equal(t, missingTerms.Data, beforeApproval.Data, "reading must not perturb readiness")
	client.rejectTerms(profile, agreement, merchantHeaders)

	customer := prepareFakeProviderCheckoutCreditWithPolicy(
		ctx,
		t,
		app,
		db,
		profile,
		false, // Checkout policy was already provisioned through HTTP.
	)
	checkout := fakePartnerMerchantFixture{ctx: ctx, db: db, app: app, engine: engine, onboarded: onboarded, customer: customer}
	approveFakePartnerCommercialTerms(t, checkout)

	ready := client.readStatus(statusPath, merchantHeaders)
	require.True(t, ready.Data.Readiness.CommercialTermsReady)
	require.True(t, ready.Data.Readiness.LocalReady)
	require.Equal(t, "unknown", ready.Data.Readiness.SettlementReadiness)
	require.NotContains(t, ready.Data.Blockers, "MERCHANT_COMMERCIAL_TERMS_REQUIRED")
	hosted := startFakePartnerCheckout(t, checkout, "merchant-onboarded-through-http")
	selection := selectFakePartnerCredit(t, engine, hosted)
	require.EqualValues(t, "approved", selection.Offer.Outcome)
	verifyFakePartnerPurchaseAfterSelection(t, checkout, hosted, selection.Generation)
}

func TestE2E_V1AgreementTemplateManagementDoesNotIssueAgreements(t *testing.T) {
	db := newMerchantFreeDevelopmentDatabase(t)
	ctx := fakeProviderCheckoutContext(t)
	app := newFakeProviderApp(t, true)
	client := onboardingHTTP{t: t, router: newFakeProviderEngine(t, app)}
	manager := onboardingHeaders(localFakeProviderActor(permission.AgreementsManageAny))
	reader := onboardingHeaders(localFakeProviderActor(permission.AgreementsReadAny))

	for _, kind := range []model.AgreementType{model.MerchantMasterAgreementType, model.AcceptancePointCommercialAnnexAgreementType} {
		body := map[string]any{"code": string(kind), "agreement_type": kind, "name": "V1 test template"}
		client.post("/admin/agreement-templates", withNewCommand(reader), body, http.StatusForbidden)
		created := client.post("/admin/agreement-templates", withNewCommand(manager), body, http.StatusCreated)
		var template agreementrs.TemplateSuccessSchema
		client.decode(created, &template)
		require.Equal(t, kind, template.Data.AgreementType)

		path := "/admin/agreement-templates/" + template.Data.ID.String()
		client.post(path+"/versions", withNewCommand(manager), map[string]any{
			"html_body": "<html><body><p>Synthetic V1 template</p></body></html>",
		}, http.StatusCreated)
		client.post(path+"/versions/1/publish", withNewCommand(manager), nil, http.StatusOK)
		client.post(path+"/activate", withNewCommand(manager), map[string]any{"version": 1}, http.StatusOK)

		client.post("/admin/agreements/generate", manager, map[string]any{
			"command_id": uuid.New(), "template_code": string(kind), "agreement_type": kind,
			"merchant_profile_id": uuid.New(), "required_acceptance_count": 1,
		}, http.StatusBadRequest)
	}

	var issued int
	err := db.QueryRow(ctx, `SELECT count(*) FROM bnpl.agreements
		WHERE agreement_type IN ('merchant_master','acceptance_point_commercial_annex')`).Scan(&issued)
	require.NoError(t, err)
	require.Zero(t, issued)
}

func onboardMerchantViaHTTP(
	t *testing.T,
	app *bootstrap.App,
	engine *gin.Engine,
	merchant model.ExternalMerchantID,
	outlet model.ExternalOutletID,
	plans []uuid.UUID,
	requestedChannel ...model.PurchaseChannel,
) (fakeProviderMerchant, onboardingOperators, map[string]string) {
	t.Helper()

	ctx := fakeProviderCheckoutContext(t)
	channel := model.OnlinePurchaseChannel
	if len(requestedChannel) > 0 {
		require.Len(t, requestedChannel, 1)
		channel = requestedChannel[0]
	}

	manager := localFakeProviderActor(
		permission.MerchantParticipationsSubmitMerchant,
		permission.MerchantParticipationsReadMerchant,
		permission.MerchantFinancingEligibilitiesRequestMerchant,
		permission.MerchantPurchaseChannelEligibilitiesRequestMerchant,
		permission.MerchantTerminalsManageMerchant,
		permission.MerchantTerminalsReadMerchant,
	)
	if channel == model.PaymentLinkPurchaseChannel {
		manager.Permissions = append(manager.Permissions, permission.MerchantPaymentLinksManageMerchant.Code)
	}

	maker := localFakeProviderActor(
		permission.PoliciesManageAny,
		permission.AgreementsManageAny,
		permission.SigningAuthoritiesManageAny,
	)
	checker := localFakeProviderActor(
		permission.PoliciesPublishAny,
		permission.PoliciesActivateAny,
		permission.AgreementsManageAny,
		permission.MerchantParticipationsManageAny,
		permission.MerchantFinancingEligibilitiesManageAny,
		permission.MerchantPurchaseChannelEligibilitiesManageAny,
		permission.SigningAuthoritiesReviewAny,
	)
	validator := localFakeProviderActor(permission.SigningAuthoritiesReviewAny)
	signer := localFakeProviderActor(permission.AgreementsAcceptMerchant, permission.AgreementsReadMerchant)

	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	merchantHeaders := onboardingWorkspaceHeaders(manager, merchant, scope)
	client := onboardingHTTP{t: t, router: engine}
	requestID := client.submit(outlet, merchantHeaders, channel)
	path := "/admin/merchant/participation-requests/" + requestID.String()
	client.post(path+"/review", onboardingCommand(checker), nil, http.StatusOK)
	approval := client.post(path+"/approve", onboardingHeaders(checker), onboardingCommandBody(), http.StatusOK)
	var approved merchantparticipationrs.ReviewSuccessSchema
	client.decode(approval, &approved)
	require.NotNil(t, approved.Data.MerchantProfileID)
	require.Equal(t, model.ApprovedMerchantParticipationRequestStatus, approved.Data.Request.Status)
	profile := *approved.Data.MerchantProfileID

	reference, err := app.External.MerchantReferenceClient.GetMerchant(ctx, merchant)
	require.NoError(t, err)
	refreshFakeProviderMerchant(t, app, merchant, reference.AggregateVersion)
	activation := map[string]any{"external_outlet_id": outlet}
	activationHeaders := onboardingCommand(checker)
	client.post(path+"/activate", activationHeaders, activation, http.StatusConflict)

	operators := onboardingOperators{
		maker: onboardingHeaders(maker), checker: onboardingHeaders(checker),
		validator: onboardingHeaders(validator), signer: onboardingWorkspaceHeaders(signer, merchant, scope),
		signerID: signer.SubjectID,
	}
	now := app.Infrastructure.Clock.Now()
	operators.checkoutAssignment = client.policies(profile, operators, now)
	agreement := client.agreement(
		profile,
		operators,
		now,
		plans,
		channel,
	)
	activationResponse := client.post(path+"/activate", activationHeaders, activation, http.StatusOK)
	var activated merchantparticipationrs.ReviewSuccessSchema
	client.decode(activationResponse, &activated)
	require.NotNil(t, activated.Data.MerchantProfileStatus)
	require.Equal(t, model.ActiveMerchantStatus, *activated.Data.MerchantProfileStatus)

	return fakeProviderMerchant{
		merchant: merchant, outlet: outlet, profile: profile, agreement: agreement, scope: scope, manager: manager,
	}, operators, onboardingHeaders(checker)
}

type onboardingOperators struct {
	checkoutAssignment uuid.UUID
	maker              map[string]string
	checker            map[string]string
	validator          map[string]string
	signer             map[string]string
	signerID           model.SubjectID
}

type onboardingHTTP struct {
	t      *testing.T
	router *gin.Engine
}

func (c onboardingHTTP) post(path string, headers map[string]string, body map[string]any, status int) *httptest.ResponseRecorder {
	c.t.Helper()

	raw, err := json.Marshal(body)
	require.NoError(c.t, err)
	return callFakePartnerCheckout(c.t, c.router, fakePartnerRequest{
		method: http.MethodPost, path: "/api/v1" + path, headers: headers, body: string(raw), status: status,
	})
}

func (c onboardingHTTP) decode(response *httptest.ResponseRecorder, into any) {
	c.t.Helper()

	require.NoError(c.t, json.Unmarshal(response.Body.Bytes(), into))
}

func (c onboardingHTTP) submit(outlet model.ExternalOutletID, headers map[string]string, channel model.PurchaseChannel) model.MerchantParticipationRequestID {
	c.t.Helper()

	const path = "/api/v1/merchant/participation-requests"
	body, err := json.Marshal(map[string]any{
		"command_id": uuid.New(), "requested_financing_plan_codes": []string{initialPaymentPlanCode},
		"requested_purchase_channels": []model.PurchaseChannel{channel}, "requested_external_outlet_ids": []model.ExternalOutletID{outlet},
	})
	require.NoError(c.t, err)
	callFakePartnerCheckout(c.t, c.router, fakePartnerRequest{
		method: http.MethodPost, path: path, headers: withoutHeader(headers, header.AuthMerchantID),
		body: string(body), status: http.StatusUnauthorized,
	})
	selected := withHeader(headers, header.AuthOutletScope, string(model.SelectedMerchantOutlets))
	selected = withHeader(selected, header.AuthOutletIDs, fmt.Sprintf("[%q]", outlet))
	callFakePartnerCheckout(c.t, c.router, fakePartnerRequest{
		method: http.MethodPost, path: path, headers: selected, body: string(body), status: http.StatusForbidden,
	})

	var wg sync.WaitGroup
	begin := make(chan struct{})
	responses := make([]*httptest.ResponseRecorder, 2)
	for i := range responses {
		wg.Go(func() {
			<-begin
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
			for k, v := range headers {
				req.Header.Set(k, v)
			}

			req.Header.Set("Content-Type", "application/json")
			out := httptest.NewRecorder()
			c.router.ServeHTTP(out, req)
			responses[i] = out
		})
	}

	close(begin)
	wg.Wait()

	require.ElementsMatch(c.t, []int{http.StatusOK, http.StatusCreated}, []int{responses[0].Code, responses[1].Code})
	var first, second merchantparticipationrs.SubmitSuccessSchema
	c.decode(responses[0], &first)
	c.decode(responses[1], &second)
	require.Equal(c.t, first.Data.Request.ID, second.Data.Request.ID)
	require.NotEqual(c.t, first.Data.Replayed, second.Data.Replayed)
	require.Equal(c.t, model.SubmittedMerchantParticipationRequestStatus, first.Data.Request.Status)
	return first.Data.Request.ID
}

func (c onboardingHTTP) policies(profile model.MerchantProfileID, op onboardingOperators, now time.Time) uuid.UUID {
	c.t.Helper()

	scope := onboardingPolicyScope{scope: "merchant_profile", subject: profile.String(), validFrom: now}
	checkout := c.installPolicy(op, configuredcheckout.FamilyCode, fakeProviderCheckoutPolicyJSON, scope)
	c.installPolicy(op, merchantcommission.FamilyCode, `{"default_rate_bps":0,"channel_rates":{},"currency":"IRR"}`, scope)
	const settlement = `{"installments":[{"month_offset":1,"day_of_month":10,"share_bps":10000}],"business_day_adjustment":"none"}`
	c.installPolicy(op, settlementpolicy.FamilyCode, settlement, scope)

	return checkout
}

type onboardingPolicyScope struct {
	scope     string
	subject   string
	validFrom time.Time
	priority  int
}

func (c onboardingHTTP) installPolicy(op onboardingOperators, family, config string, scope onboardingPolicyScope) uuid.UUID {
	c.t.Helper()

	definitionID, versionID := uuid.New(), uuid.New()
	path := "/admin/policies/" + definitionID.String()
	c.post("/admin/policies", op.maker, map[string]any{
		"policy_id": definitionID, "family_code": family, "code": "http_" + definitionID.String()[:8], "name": "HTTP onboarding fixture",
	}, http.StatusOK)
	version := c.post(path+"/versions", op.maker, map[string]any{
		"policy_version_id": versionID, "command_id": uuid.New(), "version": 1, "configuration": json.RawMessage(config),
		"conditions": json.RawMessage("null"),
	}, http.StatusOK)
	var draft struct {
		Data struct {
			Revision int `json:"revision"`
		} `json:"data"`
	}
	c.decode(version, &draft)
	require.Positive(c.t, draft.Data.Revision)
	c.post(path+"/versions/"+versionID.String()+"/publish", op.checker, map[string]any{
		"command_id": uuid.New(), "expected_revision": draft.Data.Revision, "reason": "HTTP onboarding fixture",
	}, http.StatusOK)
	priority := scope.priority
	if priority == 0 {
		priority = 99
	}

	assignmentID := uuid.New()
	c.post("/admin/policies/assignments", op.checker, map[string]any{
		"assignment_id": assignmentID, "policy_version_id": versionID, "scope": scope.scope, "subject_id": scope.subject,
		"priority": priority, "valid_from": scope.validFrom, "reason": "HTTP onboarding fixture",
	}, http.StatusOK)

	return assignmentID
}

func (c onboardingHTTP) agreement(
	profile model.MerchantProfileID,
	op onboardingOperators,
	now time.Time,
	plans []uuid.UUID,
	channel model.PurchaseChannel,
) model.AgreementID {
	c.t.Helper()

	if len(plans) == 0 {
		plans = []uuid.UUID{financingplanfixture.PayIn4UpfrontPlanID}
	}

	code := "http_" + uuid.NewString()[:8]
	created := c.post("/admin/agreement-templates", withNewCommand(op.maker), map[string]any{
		"code": code, "agreement_type": model.MerchantCooperationAgreementType, "name": "HTTP onboarding fixture",
	}, http.StatusCreated)
	var tpl agreementrs.TemplateSuccessSchema
	c.decode(created, &tpl)
	path := "/admin/agreement-templates/" + tpl.Data.ID.String()
	c.post(path+"/versions", withNewCommand(op.maker), map[string]any{
		"html_body": "<html><body><p>HTTP onboarding fixture; no legal effect.</p></body></html>",
	}, http.StatusCreated)
	c.post(path+"/versions/1/publish", withNewCommand(op.checker), nil, http.StatusOK)
	c.post(path+"/activate", withNewCommand(op.checker), map[string]any{"version": 1}, http.StatusOK)
	generated := c.post("/admin/agreements/generate", op.maker, map[string]any{
		"command_id": uuid.New(), "template_code": code, "agreement_type": model.MerchantCooperationAgreementType,
		"merchant_profile_id": profile, "guaranteed_limit_currency": model.IRRCurrency, "required_acceptance_count": 1,
		"merchant_terms": map[string]any{
			"financing_plan_ids": plans, "purchase_channels": []model.PurchaseChannel{channel},
		},
	}, http.StatusCreated)
	var issued agreementrs.OutputSuccessSchema
	c.decode(generated, &issued)
	path = "/merchant/agreements/" + issued.Data.Agreement.ID.String()
	doc := callFakePartnerCheckout(c.t, c.router, fakePartnerRequest{
		method: http.MethodGet, path: "/api/v1" + path + "/document", headers: op.signer, status: http.StatusOK,
	})
	require.True(c.t, bytes.HasPrefix(doc.Body.Bytes(), []byte("%PDF-")))
	require.Equal(c.t, issued.Data.Agreement.DocumentSHA256, doc.Header().Get("X-Document-Sha256"))

	grant := c.post("/admin/signing-authorities", op.maker, map[string]any{
		"command_id": uuid.New(), "signer_subject_id": op.signerID, "party_type": model.MerchantAgreementPartyType,
		"party_id": profile, "title": "HTTP fixture signatory",
		"scope":      model.SigningScope{Version: 1, AgreementType: model.MerchantCooperationAgreementType},
		"valid_from": now.Add(-time.Minute), "evidence_source": "synthetic-only", "evidence_reference": "http-onboarding-fixture",
		"evidence_pdf_base64": doc.Body.Bytes(),
	}, http.StatusCreated)
	var authority struct {
		Data wireSigningAuthority `json:"data"`
	}
	c.decode(grant, &authority)
	authorityPath := "/admin/signing-authorities/" + authority.Data.ID.String()
	c.post(authorityPath+"/validate", op.validator, onboardingCommandBody(), http.StatusOK)
	c.post(authorityPath+"/approve", op.checker, onboardingCommandBody(), http.StatusOK)
	accepted := c.post(path+"/accept", op.signer, map[string]any{
		"command_id": uuid.New(), "document_sha256": doc.Header().Get("X-Document-Sha256"), "template_version": issued.Data.Agreement.TemplateVersion,
	}, http.StatusOK)
	var signed agreementrs.OutputSuccessSchema
	c.decode(accepted, &signed)
	require.Equal(c.t, model.ActiveAgreementStatus, signed.Data.Agreement.Status)
	require.NotNil(c.t, signed.Data.Acceptance)
	return signed.Data.Agreement.ID
}

func (c onboardingHTTP) eligibilities(
	profile model.MerchantProfileID,
	merchant, checker map[string]string,
	requestedChannel ...model.PurchaseChannel,
) {
	c.t.Helper()

	plan := model.FinancingPlanID(financingplanfixture.PayIn4UpfrontPlanID)
	version := model.FinancingPlanVersionID(financingplanfixture.PayIn4UpfrontVersionID)
	c.post("/merchant/financing-eligibilities", merchant, map[string]any{
		"command_id": uuid.New(), "financing_plan_code": initialPaymentPlanCode, "financing_plan_version_id": version,
	}, http.StatusCreated)
	c.post("/admin/merchant/financing-eligibilities/"+profile.String()+"/financing-plans/"+plan.String()+"/approve", checker, map[string]any{
		"command_id": uuid.New(), "financing_plan_version_id": version,
	}, http.StatusOK)
	channel := model.OnlinePurchaseChannel
	if len(requestedChannel) > 0 {
		require.Len(c.t, requestedChannel, 1)
		channel = requestedChannel[0]
	}

	c.post("/merchant/purchase-channel-eligibilities", withNewCommand(merchant), map[string]any{"purchase_channel": channel}, http.StatusCreated)
	c.post("/admin/merchant/purchase-channel-eligibilities/"+profile.String()+"/channels/"+string(channel)+"/approve", checker, onboardingCommandBody(), http.StatusOK)
}

func (c onboardingHTTP) rejectTerms(profile model.MerchantProfileID, agreement model.AgreementID, merchantHeaders map[string]string) {
	c.t.Helper()

	maker := onboardingHeaders(localFakeProviderActor())
	maker = withHeader(maker, header.AuthPermissions, "bnpl:merchantcommercialterms:propose:any")
	checker := onboardingHeaders(localFakeProviderActor())
	checker = withHeader(checker, header.AuthPermissions, "bnpl:merchantcommercialterms:review:any")
	path := "/admin/merchants/" + profile.String() + "/commercial-terms/proposals"
	proposal := c.post(path, maker, map[string]any{
		"command_id": uuid.New(), "agreement_id": agreement,
		"financing_plan_version_id": model.FinancingPlanVersionID(financingplanfixture.PayIn4UpfrontVersionID),
		"purchase_channel":          "online", "reason": "Exercise readiness during independent review",
		"terms": map[string]any{
			"funding_models": []model.FundingModel{model.PlatformFundedFundingModel}, "settlement_models": []model.SettlementModel{model.DirectSettlementModel},
			"currencies": []model.Currency{model.IRRCurrency}, "currency": model.IRRCurrency, "risk_tier": model.HighRiskTier,
			"max_purchase_amount_minor": 70_000_000, "max_tenure_months": 4,
		},
	}, http.StatusCreated)
	pending := decodeFakePartnerCommercialTerms(c.t, proposal.Body.Bytes())
	require.Equal(c.t, "pending", pending.Status)

	const statusPath = "/merchant/participation/status"
	pendingStatus := c.readStatus(statusPath, merchantHeaders)
	require.False(c.t, pendingStatus.Data.Readiness.CommercialTermsReady)
	require.False(c.t, pendingStatus.Data.Readiness.LocalReady)
	reviewPath := path + "/" + pending.ProposalID + "/review"
	review := map[string]any{
		"command_id": uuid.New(), "approve": false, "reason": "Exercise rejected readiness without changing the profile",
	}
	c.post(reviewPath, checker, review, http.StatusForbidden)
	checker = withHeader(checker, header.AuthTenantID, maker[header.AuthTenantID])
	checker = withHeader(checker, header.AuthContextID, maker[header.AuthContextID])
	declined := c.post(reviewPath, checker, review, http.StatusOK)
	rejected := decodeFakePartnerCommercialTerms(c.t, declined.Body.Bytes())
	require.Equal(c.t, "rejected", rejected.Status)
	require.Equal(c.t, pendingStatus.Data, c.readStatus(statusPath, merchantHeaders).Data)
}

type onboardingStatus struct {
	Data struct {
		Agreement struct {
			Effective bool `json:"effective"`
		} `json:"agreement"`
		Readiness struct {
			LocalReady           bool   `json:"local_ready"`
			CommercialTermsReady bool   `json:"commercial_terms_ready"`
			SettlementReadiness  string `json:"settlement_readiness"`
		} `json:"readiness"`
		Blockers []string `json:"-"`
	} `json:"data"`
}

func (c onboardingHTTP) readStatus(path string, headers map[string]string) onboardingStatus {
	c.t.Helper()

	response := callFakePartnerCheckout(c.t, c.router, fakePartnerRequest{
		method: http.MethodGet, path: "/api/v1" + path, headers: headers, status: http.StatusOK,
	})
	var out onboardingStatus
	c.decode(response, &out)
	var blockers merchantparticipationrs.StatusSuccessSchema
	c.decode(response, &blockers)
	for _, blocker := range blockers.Data.Blockers {
		out.Data.Blockers = append(out.Data.Blockers, blocker.Code)
	}

	return out
}

func onboardingHeaders(actor permission.AuthContext) map[string]string {
	headers := authHeaders(actor.SubjectID, actor.Permissions...)
	headers[header.AuthTenantID] = actor.TenantID.String()
	headers[header.AuthContextID] = actor.ContextID.String()
	return headers
}

func onboardingWorkspaceHeaders(actor permission.AuthContext, merchant model.ExternalMerchantID, scope model.MerchantOutletScope) map[string]string {
	headers := onboardingHeaders(actor)
	headers[header.AuthMerchantID] = merchant.String()
	headers[header.AuthOutletScope] = string(scope.Kind)
	headers[header.AuthOutletIDs] = "[]"
	return headers
}

func withNewCommand(headers map[string]string) map[string]string {
	return withHeader(headers, header.IdempotencyKey, uuid.NewString())
}

func onboardingCommand(actor permission.AuthContext) map[string]string {
	return withNewCommand(onboardingHeaders(actor))
}

func onboardingCommandBody() map[string]any {
	return map[string]any{"command_id": uuid.New()}
}
