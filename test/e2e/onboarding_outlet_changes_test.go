//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// changingOutletReference overlays a deterministic sequence of Merchant-owned
// observations on the genuine configured adapter. Point, channel and legal
// reference evidence still comes from the configured provider.
type changingOutletReference struct {
	extmerchant.ReferenceClient
	extmerchant.SalesChannelReferenceClient
	owner      model.ExternalMerchantID
	mu         sync.RWMutex
	version    int64
	physical   *bool
	visible    int
	closeFirst bool
}

func (r *changingOutletReference) observe(version int64, physical *bool, visible int, closeFirst bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.version, r.physical, r.visible, r.closeFirst = version, physical, visible, closeFirst
}

func (r *changingOutletReference) GetMerchant(ctx context.Context, owner model.ExternalMerchantID) (extmerchant.MerchantRef, error) {
	ref, err := r.ReferenceClient.GetMerchant(ctx, owner)
	if err == nil && owner == r.owner {
		r.mu.RLock()
		defer r.mu.RUnlock()
		ref.HasPhysicalOutlet = r.physical
		ref.AggregateVersion = r.version
	}
	return ref, err
}

func (r *changingOutletReference) ListMerchantOutlets(ctx context.Context, owner model.ExternalMerchantID, size uint32, page string) (extmerchant.ListOutletsResult, error) {
	result, err := r.ReferenceClient.ListMerchantOutlets(ctx, owner, size, page)
	if err != nil || owner != r.owner {
		return result, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	result.Outlets = result.Outlets[:min(r.visible, len(result.Outlets))]
	if len(result.Outlets) > 0 && r.closeFirst {
		result.Outlets[0].Status = extmerchant.OperationalStatusClosed
		result.Outlets[0].AggregateVersion++
		result.Outlets[0].Versions.OutletAggregateVersion++
	}
	return result, nil
}

func (r *changingOutletReference) GetOutlet(ctx context.Context, owner model.ExternalMerchantID, id model.ExternalOutletID) (extmerchant.OutletRef, error) {
	if owner != r.owner {
		return r.ReferenceClient.GetOutlet(ctx, owner, id)
	}
	result, err := r.ListMerchantOutlets(ctx, owner, 0, "")
	if err != nil {
		return extmerchant.OutletRef{}, err
	}
	for _, observed := range result.Outlets {
		if observed.OutletID == id {
			ref, err := r.ReferenceClient.GetOutlet(ctx, owner, id)
			if err == nil {
				ref.Status, ref.AggregateVersion, ref.Versions = observed.Status, observed.AggregateVersion, observed.Versions
			}
			return ref, err
		}
	}
	return extmerchant.OutletRef{}, extmerchant.ErrReferenceNotFound
}

func TestE2E_OnboardingOutletFactsChangeWithoutAffectingPoint(t *testing.T) {
	verifyOnboardingOutletVariations(t, false)
}

func TestE2E_CorporateOnboardingStopsWithoutSigningAuthority(t *testing.T) {
	verifyOnboardingOutletVariations(t, true)
}

func verifyOnboardingOutletVariations(t *testing.T, corporate bool) {
	t.Helper()
	db := newMerchantFreeDevelopmentDatabase(t)
	ctx := fakeProviderCheckoutContext(t)
	root, err := repositoryRoot()
	require.NoError(t, err)
	fixture := filepath.Join(
		root,
		"test",
		"e2e",
		"testdata",
		"fake_providers",
		"merchants-mixed.yaml",
	)
	if corporate {
		data, err := os.ReadFile(fixture)
		require.NoError(t, err)
		source := string(data)
		// The official legal-reference contract carries verified company identity,
		// not representative authority. No authority is inserted or fabricated.
		oldParty := "              individual:\n                national_code: \"0100000005\"\n                legal_given_name: Test Given\n                legal_family_name: Test Family"
		newParty := "              company:\n                registered_legal_name: Synthetic Corporate Merchant\n                national_identifier: \"00123456789\""
		require.Contains(t, source, oldParty)
		source = strings.Replace(source, oldParty, newParty, 1)
		source = strings.Replace(source, "legal_data_version: social-individual-rev-1", "legal_data_version: synthetic-company-rev-1", 1)
		source = strings.Replace(source, "merchant_type: MERCHANT_TYPE_INDIVIDUAL", "merchant_type: MERCHANT_TYPE_LEGAL_ENTITY", 1)
		fixture = filepath.Join(t.TempDir(), "corporate-merchants.yaml")
		require.NoError(t, os.WriteFile(fixture, []byte(source), 0600))
	}
	app := newFakeProviderApp(t, true, func(cfg *config.Config) {
		cfg.External.Merchant.Fake.FixturesFile = fixture
	})
	merchant, err := model.ParseExternalMerchantID("8ae8a0b4-377f-4731-9c25-a44a3afaf201")
	require.NoError(t, err)

	no, yes := false, true
	var changing *changingOutletReference
	if !corporate {
		changing = &changingOutletReference{
			ReferenceClient:             app.External.MerchantReferenceClient,
			SalesChannelReferenceClient: app.External.MerchantSalesChannels,
			owner:                       merchant, version: 1, physical: &no,
		}
		app.External.MerchantReferenceClient = changing
		app.UseCases, err = app.NewUseCases()
		require.NoError(t, err)
	}
	router := newFakeProviderEngine(t, app)
	client := onboardingHTTP{t: t, router: router}
	manager := localFakeProviderActor(permission.MerchantParticipationsSubmitMerchant, permission.MerchantParticipationsReadMerchant, permission.AgreementsReadMerchant, permission.MerchantPaymentLinksManageMerchant)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	headers := onboardingWorkspaceHeaders(manager, merchant, scope)
	admin := localFakeProviderActor(permission.AgreementsManageAny, permission.FinancingPlansManageAny)
	adminHeaders := onboardingCommand(admin)
	for _, kind := range []model.AgreementType{model.MerchantMasterAgreementType, model.AcceptancePointCommercialAnnexAgreementType} {
		var template struct {
			Data struct {
				ID model.AgreementTemplateID `json:"id"`
			}
		}
		code := "outlet_change_" + string(kind)
		client.decode(client.post("/admin/agreement-templates", withNewCommand(adminHeaders), map[string]any{"code": code, "agreement_type": kind, "name": code}, http.StatusCreated), &template)
		path := "/admin/agreement-templates/" + template.Data.ID.String()
		var version struct {
			Data struct {
				Version int `json:"version"`
			}
		}
		client.decode(client.post(path+"/versions", withNewCommand(adminHeaders), map[string]any{"html_body": "<html><body><p>{{.Party.name}}</p></body></html>"}, http.StatusCreated), &version)
		client.post(fmt.Sprintf("%s/versions/%d/publish", path, version.Data.Version), withNewCommand(adminHeaders), nil, http.StatusOK)
		client.post(path+"/activate", withNewCommand(adminHeaders), map[string]any{"version": version.Data.Version}, http.StatusOK)
	}
	seedAnnexProvisioningPolicy(t, ctx, app)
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

	const path = "/merchant/onboarding/draft"
	type draftData struct {
		ID       model.MerchantOnboardingDraftID `json:"id"`
		Revision int64                           `json:"revision"`
		Sealed   bool                            `json:"sealed"`
	}
	openSelected := func(channel string, startNew bool) draftData {
		t.Helper()
		var draft struct {
			Data draftData `json:"data"`
		}
		open := path
		if startNew {
			open += "?start_new=true"
		}
		client.decode(client.post(open, withNewCommand(headers), nil, http.StatusOK), &draft)
		require.False(t, draft.Data.Sealed)
		body, err := json.Marshal(map[string]any{"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision, "sales_channel_id": channel})
		require.NoError(t, err)
		client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodPut, path: "/api/v1" + path + "/sales-channel", headers: withNewCommand(headers), body: string(body), status: http.StatusOK}), &draft)
		return draft.Data
	}
	seal := func(draft draftData) draftData {
		t.Helper()
		var out struct {
			Data draftData `json:"data"`
		}
		client.decode(client.post(path+"/seal", withNewCommand(headers), map[string]any{"draft_id": draft.ID, "expected_revision": draft.Revision}, http.StatusOK), &out)
		require.True(t, out.Data.Sealed)
		return out.Data
	}
	readWizard := func(id model.MerchantOnboardingDraftID) merchantparticipationuc.OnboardingWizardStatus {
		t.Helper()
		var out struct {
			Data merchantparticipationuc.OnboardingWizardStatus `json:"data"`
		}
		client.decode(callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/merchant/onboarding/status?draft_id=" + id.String(), headers: headers, status: http.StatusOK}), &out)
		return out.Data
	}
	assertOutlets := func(count int, firstClosed bool) {
		t.Helper()
		refs, err := app.External.MerchantReferenceClient.ListMerchantOutlets(ctx, merchant, 0, "")
		require.NoError(t, err)
		require.Len(t, refs.Outlets, count)
		if count > 0 {
			first, err := app.External.MerchantReferenceClient.GetOutlet(ctx, merchant, refs.Outlets[0].OutletID)
			require.NoError(t, err)
			if firstClosed {
				require.Equal(t, extmerchant.OperationalStatusClosed, first.Status)
			} else {
				require.Equal(t, extmerchant.OperationalStatusActive, first.Status)
			}
		}
	}
	if !corporate {
		assertOutlets(0, false)
	}
	draft := openSelected("synthetic-social-channel", false)
	if !corporate {
		// One physical outlet opens after channel selection, before Seal.
		changing.observe(2, &yes, 1, false)
		assertOutlets(1, false)
	}
	draft = seal(draft)
	snapshot := func() string {
		t.Helper()
		var saved string
		require.NoError(t, db.QueryRow(ctx, "SELECT submission_snapshot::text FROM bnpl.merchant_onboarding_drafts WHERE id=$1", draft.ID).Scan(&saved))
		return saved
	}
	sealed := snapshot()
	if !corporate {
		// A second outlet opens after Seal while the application is unchanged.
		// Unknown aggregate physical-outlet fact must not infer false or block.
		changing.observe(3, nil, 2, false)
		assertOutlets(2, false)
	}
	var advance struct {
		Data struct {
			Wizard     merchantparticipationuc.OnboardingWizardStatus `json:"wizard"`
			WaitingFor string                                         `json:"waiting_for"`
		} `json:"data"`
	}
	client.decode(client.post("/merchant/onboarding/applications/"+draft.ID.String()+"/advance", headers, nil, http.StatusOK), &advance)
	require.Equal(t, "master_consent", advance.Data.WaitingFor)
	require.NotNil(t, advance.Data.Wizard.Master)
	master := *advance.Data.Wizard.Master
	ref, err := app.External.MerchantReferenceClient.GetMerchant(ctx, merchant)
	require.NoError(t, err)
	signer := localFakeProviderActor(permission.AgreementsAcceptMerchant)
	signer.SubjectID = model.SubjectID(ref.ContractingSubjectID.UUID())
	signerHeaders := onboardingWorkspaceHeaders(signer, merchant, scope)
	accept := func(prefix string, doc merchantparticipationuc.OnboardingWizardDocument, status int) {
		t.Helper()
		client.post(prefix+doc.ID.String()+"/accept", withNewCommand(signerHeaders), map[string]any{"accepted": true, "template_id": doc.TemplateID, "template_version": doc.TemplateVersion, "document_sha256": doc.Digest}, status)
	}
	if corporate {
		require.Equal(t, model.LegalEntityMerchantType, *ref.MerchantType)
		require.Equal(t, "master_acceptance", advance.Data.Wizard.CurrentStage)
		require.False(t, advance.Data.Wizard.OnboardingComplete)
		require.Contains(t, advance.Data.Wizard.Blockers, merchantparticipationuc.StatusBlocker{Code: "MERCHANT_SIGNING_AUTHORITY_REQUIRED"})
		accept("/merchant/master-agreements/", master, http.StatusConflict)
		require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
		var consents, points, links int
		require.NoError(t, db.QueryRow(ctx, "SELECT (SELECT count(*) FROM bnpl.merchant_onboarding_consents), (SELECT count(*) FROM bnpl.merchant_acceptance_points), (SELECT count(*) FROM bnpl.merchant_payment_links)").Scan(&consents, &points, &links))
		require.Zero(t, consents+points+links)
		return
	}
	accept("/merchant/master-agreements/", master, http.StatusOK)
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	pending := readWizard(draft.ID)
	require.Len(t, pending.Points, 1)
	require.Len(t, pending.Points[0].Annexes, 1)
	point := pending.Points[0].ID
	annex := pending.Points[0].Annexes[0]
	accept("/merchant/acceptance-point-annexes/", annex, http.StatusOK)
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	active := readWizard(draft.ID)
	require.True(t, active.OnboardingComplete)
	require.Equal(t, model.ActiveAcceptancePointStatus, active.Points[0].Status)
	require.Equal(t, point, active.Points[0].ID)
	require.Equal(t, annex.ID, active.Points[0].Annexes[0].ID)
	require.JSONEq(t, sealed, snapshot())
	var links int
	require.NoError(t, db.QueryRow(ctx, "SELECT count(*) FROM bnpl.merchant_payment_links WHERE merchant_acceptance_point_id=$1", point).Scan(&links))
	require.Zero(t, links)
	client.post("/merchant/payment-links", withNewCommand(headers), map[string]any{"point_id": point, "expected_activation_revision": active.Points[0].LifecycleRevision}, http.StatusCreated)

	// After activation the original outlet closes and a third physical outlet opens.
	changing.observe(4, &yes, 3, true)
	assertOutlets(3, true)
	after := readWizard(draft.ID)
	require.Equal(t, active.Points[0].LifecycleRevision, after.Points[0].LifecycleRevision)
	require.Equal(t, active.Points[0].Annexes, after.Points[0].Annexes)
	require.Equal(t, active.Master.ID, after.Master.ID)
	require.True(t, after.OnboardingComplete)
	require.EqualValues(t, 1, after.Points[0].PaymentLinks.ValidPublishedCount)
	require.EqualValues(t, 1, after.Points[0].PaymentLinks.UsablePublishedCount)
	require.JSONEq(t, sealed, snapshot())

	// Unknown physical-outlet fact is accepted at Seal for a separate channel.
	changing.observe(5, nil, 3, true)
	seal(openSelected("synthetic-social-channel-second", true))
	// Explicit false remains valid for a different channel; absence must not be
	// converted to a demand to create a synthetic physical outlet.
	changing.observe(6, &no, 0, false)
	seal(openSelected("synthetic-website-channel-active", true))
	var points, outlets, terminals int
	require.NoError(t, db.QueryRow(ctx, "SELECT (SELECT count(*) FROM bnpl.merchant_acceptance_points), (SELECT count(*) FROM bnpl.merchant_outlets), (SELECT count(*) FROM bnpl.merchant_terminals)").Scan(&points, &outlets, &terminals))
	require.Equal(t, 1, points)
	require.Zero(t, outlets+terminals)
	require.NoError(t, db.QueryRow(ctx, "SELECT count(*) FROM bnpl.merchant_payment_links WHERE merchant_acceptance_point_id=$1", point).Scan(&links))
	require.Equal(t, 1, links)
}
