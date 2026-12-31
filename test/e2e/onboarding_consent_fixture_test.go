//go:build development && e2e

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

type onboardingConsentFixture struct {
	db                                           *pgxpool.Pool
	ctx                                          context.Context
	app                                          *bootstrap.App
	clk                                          *adapterclock.Fixed
	router                                       *gin.Engine
	client                                       onboardingHTTP
	merchant                                     model.ExternalMerchantID
	merchantHeaders, adminHeaders, signerHeaders map[string]string
	draftID                                      model.MerchantOnboardingDraftID
	draftRevision                                int64
	master                                       merchantparticipationuc.OnboardingWizardDocument
	readWizard                                   func() merchantparticipationuc.OnboardingWizardStatus
	accept                                       func(path string, document merchantparticipationuc.OnboardingWizardDocument)
}

// newOnboardingConsentFixture establishes a genuinely sealed Merchant application
// and accepts its exact issued Master document over the real HTTP entrypoints.
// No continuation worker has run yet; callers can independently exercise it.
func newOnboardingConsentFixture(t *testing.T) onboardingConsentFixture {
	t.Helper()
	db := newMerchantFreeDevelopmentDatabase(t)
	ctx := fakeProviderCheckoutContext(t)
	app := newFakeProviderApp(t, true)
	clk := adapterclock.NewFixed(app.Infrastructure.Clock.Now(), app.Infrastructure.Clock.BusinessLocation())
	useFakeProviderTestClock(t, app, &clk)
	router := newFakeProviderEngine(t, app)
	client := onboardingHTTP{t: t, router: router}
	merchant, err := model.ParseExternalMerchantID("8ae8a0b4-377f-4731-9c25-a44a3afaf201")
	require.NoError(t, err)

	manager := localFakeProviderActor(permission.MerchantParticipationsSubmitMerchant, permission.MerchantParticipationsReadMerchant, permission.AgreementsReadMerchant)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	merchantHeaders := onboardingWorkspaceHeaders(manager, merchant, scope)
	admin := localFakeProviderActor(permission.AgreementsManageAny, permission.MerchantParticipationsManageAny)
	adminHeaders := onboardingCommand(admin)

	for _, typ := range []model.AgreementType{model.MerchantMasterAgreementType, model.AcceptancePointCommercialAnnexAgreementType} {
		var template struct {
			Data struct {
				ID model.AgreementTemplateID `json:"id"`
			}
		}
		code := "fresh_purchase_" + string(typ)
		client.decode(client.post("/admin/agreement-templates", withNewCommand(adminHeaders), map[string]any{"code": code, "agreement_type": typ, "name": code}, http.StatusCreated), &template)
		path := "/admin/agreement-templates/" + template.Data.ID.String()
		var version struct {
			Data struct {
				Version int `json:"version"`
			}
		}
		client.decode(client.post(path+"/versions", withNewCommand(adminHeaders), map[string]any{"html_body": "<html lang=\"fa\" dir=\"rtl\"><body><h1>شرایط پذیرنده</h1><p>{{.Party.name}}</p></body></html>"}, http.StatusCreated), &version)
		client.post(fmt.Sprintf("%s/versions/%d/publish", path, version.Data.Version), withNewCommand(adminHeaders), nil, http.StatusOK)
		client.post(path+"/activate", withNewCommand(adminHeaders), map[string]any{"version": version.Data.Version}, http.StatusOK)
	}

	seedAnnexProvisioningPolicy(t, ctx, app)
	// Platform defaults are established before any Merchant draft exists.
	seedAnnexPolicy(
		t,
		ctx,
		app,
		"global",
		"*",
		merchantcommission.FamilyCode,
		`{"default_rate_bps":123,"channel_rates":{},"currency":"IRR"}`,
	)
	seedAnnexPolicy(
		t,
		ctx,
		app,
		"global",
		"*",
		merchantsettlement.FamilyCode,
		`{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`,
	)
	seedAnnexPolicy(
		t,
		ctx,
		app,
		"global",
		"*",
		configuredcheckout.FamilyCode,
		fakeProviderCheckoutPolicyJSON,
	)
	var existingProfiles, existingPoints int
	require.NoError(t, db.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM bnpl.merchant_profiles WHERE external_merchant_id=$1),
 (SELECT count(*) FROM bnpl.merchant_acceptance_points WHERE external_merchant_id=$1)`, merchant).Scan(&existingProfiles, &existingPoints))
	require.Zero(t, existingProfiles)
	require.Zero(t, existingPoints)

	const draftPath = "/merchant/onboarding/draft"
	var draft struct {
		Data struct {
			ID       model.MerchantOnboardingDraftID `json:"id"`
			Revision int64                           `json:"revision"`
			Sealed   bool                            `json:"sealed"`
		}
	}
	client.decode(client.post(draftPath, withNewCommand(merchantHeaders), nil, http.StatusOK), &draft)
	require.False(t, draft.Data.Sealed)
	selection, err := json.Marshal(map[string]any{"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision, "sales_channel_id": "synthetic-social-channel"})
	require.NoError(t, err)
	client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodPut, path: "/api/v1" + draftPath + "/sales-channel", headers: withNewCommand(merchantHeaders), body: string(selection), status: http.StatusOK}), &draft)
	client.decode(client.post(draftPath+"/seal", withNewCommand(merchantHeaders), map[string]any{"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision}, http.StatusOK), &draft)
	require.True(t, draft.Data.Sealed)

	applicationPath := "/merchant/onboarding/applications/" + draft.Data.ID.String()
	type advanceData struct {
		Wizard     merchantparticipationuc.OnboardingWizardStatus `json:"wizard"`
		WaitingFor string                                         `json:"waiting_for"`
	}
	advance := func() advanceData {
		t.Helper()
		var out struct {
			Data advanceData `json:"data"`
		}
		client.decode(client.post(applicationPath+"/advance", merchantHeaders, nil, http.StatusOK), &out)
		return out.Data
	}
	initial := advance()
	require.Equal(t, "master_consent", initial.WaitingFor)
	require.NotNil(t, initial.Wizard.Master)
	reference, err := app.External.MerchantReferenceClient.GetMerchant(ctx, merchant)
	require.NoError(t, err)
	signer := localFakeProviderActor(permission.AgreementsAcceptMerchant)
	signer.SubjectID = model.SubjectID(reference.ContractingSubjectID.UUID())
	signerHeaders := onboardingWorkspaceHeaders(signer, merchant, scope)
	accept := func(path string, document merchantparticipationuc.OnboardingWizardDocument) {
		t.Helper()
		pdf := callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/merchant/agreements/" + document.ID.String() + "/document", headers: merchantHeaders, status: http.StatusOK})
		require.True(t, bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-")))
		require.Equal(t, document.Digest, fmt.Sprintf("%x", sha256.Sum256(pdf.Body.Bytes())))
		client.post(path+document.ID.String()+"/accept", withNewCommand(signerHeaders), map[string]any{"accepted": true, "template_id": document.TemplateID, "template_version": document.TemplateVersion, "document_sha256": document.Digest}, http.StatusOK)
	}
	accept("/merchant/master-agreements/", *initial.Wizard.Master)

	readWizard := func() merchantparticipationuc.OnboardingWizardStatus {
		t.Helper()
		var out struct {
			Data merchantparticipationuc.OnboardingWizardStatus
		}
		response := callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/merchant/onboarding/status?draft_id=" + draft.Data.ID.String(), headers: merchantHeaders, status: http.StatusOK})
		client.decode(response, &out)
		return out.Data
	}
	return onboardingConsentFixture{
		db: db, ctx: ctx, app: app, clk: &clk, router: router, client: client,
		merchant: merchant, merchantHeaders: merchantHeaders, adminHeaders: adminHeaders,
		signerHeaders: signerHeaders, draftID: draft.Data.ID, draftRevision: draft.Data.Revision,
		master: *initial.Wizard.Master, readWizard: readWizard, accept: accept,
	}
}
