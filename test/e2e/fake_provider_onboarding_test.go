//go:build e2e && development

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/merchantlifecycle"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantterminalrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	settlementpolicy "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
	"github.com/parstis/bnpl-backend/test/support/gotenbergfixture"
)

type fakeProviderMerchant struct {
	merchant  model.ExternalMerchantID
	outlet    model.ExternalOutletID
	profile   model.MerchantProfileID
	agreement model.AgreementID
	scope     model.MerchantOutletScope
	manager   permission.AuthContext
}

func TestE2E_FakeProviderMerchantOnboarding(t *testing.T) {
	resetDatabase(t)

	app := newFakeProviderApp(t, false)
	onboarded := onboardFakeProviderMerchant(t, app)

	engine := newFakeProviderEngine(t, app)
	path := "/api/v1/merchant/outlets/" + onboarded.outlet.String() + "/terminal"
	headers := authHeaders(onboarded.manager.SubjectID, onboarded.manager.Permissions...)
	headers[header.AuthTenantID] = onboarded.manager.TenantID.String()
	headers[header.AuthContextID] = onboarded.manager.ContextID.String()
	headers[header.AuthMerchantID] = onboarded.merchant.String()
	headers[header.AuthOutletScope] = string(onboarded.scope.Kind)
	headers[header.AuthOutletIDs] = "[]"
	headers[header.IdempotencyKey] = "fake-provider-terminal"
	headers["Content-Type"] = "application/json"

	provision := func(headers map[string]string, body string, status int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		for name, value := range headers {
			req.Header.Set(name, value)
		}

		out := httptest.NewRecorder()
		engine.ServeHTTP(out, req)
		require.Equal(t, status, out.Code)

		return out
	}

	provision(withoutHeader(headers, header.AuthMerchantID), `{"purchase_channel":"online"}`, http.StatusUnauthorized)
	provision(headers, `{}`, http.StatusUnprocessableEntity)
	provision(headers, `{"purchase_channel":"payment_link"}`, http.StatusUnprocessableEntity)
	issued := provision(headers, `{"purchase_channel":"online"}`, http.StatusCreated)
	require.Equal(t, "no-store", issued.Header().Get("Cache-Control"))
	var first merchantterminalrs.ProvisionSuccessSchema
	err := json.Unmarshal(issued.Body.Bytes(), &first)
	require.NoError(t, err)
	require.NotEmpty(t, first.Data.APIKey)
	require.False(t, first.Data.Replayed)
	require.Equal(t, onboarded.merchant, first.Data.ExternalMerchantID)

	replayed := provision(headers, `{"purchase_channel":"online"}`, http.StatusOK)
	var replay merchantterminalrs.ProvisionSuccessSchema
	err = json.Unmarshal(replayed.Body.Bytes(), &replay)
	require.NoError(t, err)
	require.True(t, replay.Data.Replayed)
	require.Equal(t, first.Data.TerminalID, replay.Data.TerminalID)
	require.True(t, first.Data.APIKey == replay.Data.APIKey, "an exact replay must recover the same credential")
	provision(headers, `{"purchase_channel":"pos"}`, http.StatusConflict)

	get := httptest.NewRequest(http.MethodGet, path, nil)
	for name, value := range headers {
		get.Header.Set(name, value)
	}

	read := httptest.NewRecorder()
	engine.ServeHTTP(read, get)
	require.Equal(t, http.StatusOK, read.Code)
	require.False(t, bytes.Contains(read.Body.Bytes(), []byte(first.Data.APIKey)), "terminal reads must not disclose credentials")
	var found merchantterminalrs.GetSuccessSchema
	err = json.Unmarshal(read.Body.Bytes(), &found)
	require.NoError(t, err)
	require.Len(t, found.Data, 1)
	require.Equal(t, first.Data.TerminalID, found.Data[0].TerminalID)
}

func newFakeProviderApp(t *testing.T, payment bool, options ...func(*config.Config)) *bootstrap.App {
	t.Helper()

	// Legacy tests install these disposable seed helpers after TestMain has
	// booted its first process. Remove only those fixture definitions before
	// bootstrapping another real application; keep the integrity check active.
	if !payment {
		_, err := testDB.Exec(t.Context(), `
			DROP FUNCTION IF EXISTS bnpl.seed_test_merchant_agreement(uuid, uuid, jsonb, boolean);
			DROP FUNCTION IF EXISTS bnpl.seed_test_signing_authority(uuid, uuid, text, text, text, timestamptz);
		`)
		require.NoError(t, err)
	}

	root, err := repositoryRoot()
	require.NoError(t, err)

	t.Setenv("GIN_RESPONSE_LOGGING_ENABLED", "false")
	t.Setenv("GIN_HTTP_DEBUG_LOGGER_ENABLED", "false")
	t.Setenv("TRACE_PROVIDER", "noop")
	cfg, err := config.Load(filepath.Join(root, "configs/runtime.yaml"))
	require.NoError(t, err)
	cfg.Runtime.Environment = "test"
	cfg.External.Merchant.Provider = "fake"
	cfg.External.Merchant.Fake.FixturesFile = filepath.Join(
		root,
		"test",
		"e2e",
		"testdata",
		"fake_providers",
		"merchants.yaml",
	)
	if payment {
		configureFakeProviderPayment(t, root, cfg)
	}

	// Run real Gotenberg and private filesystem storage in the test sandbox.
	cfg.Infrastructure.ObjectStorage.Provider = "filesystem"
	cfg.Infrastructure.ObjectStorage.Filesystem.RootDir = t.TempDir()
	cfg.Infrastructure.Renderer.Provider = "gotenberg"
	cfg.Infrastructure.Renderer.Gotenberg.BaseURL = gotenbergfixture.Start(t)
	cfg.Usecases.AgreementIssuer = config.AgreementIssuer{
		ExternalID:     "synthetic-issuer",
		LegalName:      "Synthetic BNPL Issuer",
		RegistrationID: "synthetic-registration",
		Revision:       "1",
	}
	for _, option := range options {
		option(cfg)
	}

	require.NoError(t, cfg.Validate())

	app, err := bootstrap.NewApp(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, app.Close()) })

	return app
}

func onboardFakeProviderMerchant(t *testing.T, app *bootstrap.App, extraSignedPlans ...model.FinancingPlanID) fakeProviderMerchant {
	t.Helper()

	ctx := t.Context()
	merchant, err := model.ParseExternalMerchantID("11111111-1111-4111-8111-111111111111")
	require.NoError(t, err)
	outlet, err := model.ParseExternalOutletID("33333333-3333-4333-8333-333333333333")
	require.NoError(t, err)
	reference, err := app.External.MerchantReferenceClient.GetMerchant(ctx, merchant)
	require.NoError(t, err)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	merchantCtx := permission.WithMerchantWorkspace(ctx, permission.MerchantWorkspace{MerchantID: merchant, Scope: scope})
	manager := localFakeProviderActor(
		permission.MerchantParticipationsSubmitMerchant,
		permission.MerchantTerminalsManageMerchant,
		permission.MerchantTerminalsReadMerchant,
		permission.MerchantPurchaseChannelEligibilitiesRequestMerchant,
		permission.MerchantFinancingEligibilitiesRequestMerchant,
	)
	maker := localFakeProviderActor(permission.SigningAuthoritiesManageAny)
	validator := localFakeProviderActor(permission.SigningAuthoritiesReviewAny)
	reviewer := localFakeProviderActor(permission.SigningAuthoritiesReviewAny)
	signer := localFakeProviderActor(permission.AgreementsAcceptMerchant)

	require.NotEqual(t, manager.SubjectID.UUID(), merchant.UUID())
	require.NotEqual(t, manager.SubjectID.UUID(), reference.ContractingSubjectID.UUID())
	require.NotEqual(t, signer.SubjectID.UUID(), reference.ContractingSubjectID.UUID())

	channels := []model.PurchaseChannel{model.OnlinePurchaseChannel, model.PaymentLinkPurchaseChannel}
	participation := app.UseCases.MerchantParticipation
	submitted, err := participation.Submit(merchantCtx, merchantparticipationuc.SubmitInput{
		Auth:      manager,
		CommandID: uuid.New(),
		Payload: model.MerchantParticipationRequestPayload{
			RequestedFinancingPlanCodes: []string{initialPaymentPlanCode},
			RequestedPurchaseChannels:   channels,
			RequestedExternalOutletIDs:  []model.ExternalOutletID{outlet},
		},
	})
	require.NoError(t, err)
	require.Equal(t, model.SubmittedMerchantParticipationRequestStatus, submitted.Request.Status)

	_, err = participation.StartReview(ctx, merchantparticipationuc.StartReviewInput{
		Auth: reviewer, CommandID: uuid.New(), RequestID: submitted.Request.ID,
	})
	require.NoError(t, err)
	approved, err := participation.Approve(ctx, merchantparticipationuc.ReviewInput{
		Auth: reviewer, CommandID: uuid.New(), RequestID: submitted.Request.ID,
	})
	require.NoError(t, err)
	require.NotNil(t, approved.MerchantProfile)
	require.Equal(t, model.PendingReviewMerchantStatus, approved.MerchantProfile.Status)
	require.NotNil(t, approved.MerchantProfile.ExternalSubjectID)
	require.Equal(t, reference.ContractingSubjectID, *approved.MerchantProfile.ExternalSubjectID)
	require.NotEqual(t, manager.SubjectID.UUID(), approved.MerchantProfile.ExternalSubjectID.UUID())
	profile := approved.MerchantProfile.ID

	refreshFakeProviderMerchant(t, app, merchant, reference.AggregateVersion)

	activation := merchantparticipationuc.ActivationInput{
		Auth: reviewer, CommandID: uuid.New(), RequestID: submitted.Request.ID, OutletID: outlet,
	}
	_, err = participation.Activate(ctx, activation)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	issueFakeProviderCommercialPolicies(t, app, maker, reviewer, profile)

	planID := model.FinancingPlanID(financingplanfixture.PayIn4UpfrontPlanID)
	signedAgreement := signFakeProviderAgreement(
		t,
		app,
		merchantCtx,
		fakeAgreementParties{
			merchant:  merchant,
			profile:   profile,
			signer:    signer,
			maker:     maker,
			validator: validator,
			reviewer:  reviewer,
		},
		channels,
		append([]model.FinancingPlanID{planID}, extraSignedPlans...)...,
	)

	activated, err := participation.Activate(ctx, activation)
	require.NoError(t, err)
	require.Equal(t, model.ActiveMerchantStatus, activated.MerchantProfile.Status)
	require.NotNil(t, activated.MerchantProfile.ExternalSubjectID)
	require.Equal(t, reference.ContractingSubjectID, *activated.MerchantProfile.ExternalSubjectID)
	require.Empty(t, activated.MerchantProfile.Currencies, "onboarding and Merchant references cannot invent commercial currency")
	require.Empty(t, activated.MerchantProfile.FundingModels, "onboarding cannot invent a funding model")

	eligibility := app.UseCases.MerchantEligibility
	versionID := model.FinancingPlanVersionID(financingplanfixture.PayIn4UpfrontVersionID)
	_, err = eligibility.RequestFinancing(merchantCtx, merchanteligibilityuc.RequestFinancingInput{
		Auth: manager, CommandID: uuid.New(), PlanCode: initialPaymentPlanCode, VersionID: versionID,
	})
	require.NoError(t, err)
	_, err = eligibility.DecideFinancing(ctx, merchanteligibilityuc.DecideFinancingInput{
		Auth: reviewer, CommandID: uuid.New(), MerchantProfileID: profile,
		FinancingPlanID: planID, VersionID: versionID, Action: merchanteligibilityuc.ApproveAction,
	})
	require.NoError(t, err)
	for _, channel := range channels {
		_, err := eligibility.RequestChannel(merchantCtx, merchanteligibilityuc.RequestChannelInput{
			Auth: manager, CommandID: uuid.New(), Channel: channel,
		})
		require.NoError(t, err)
		_, err = eligibility.DecideChannel(ctx, merchanteligibilityuc.DecideChannelInput{
			Auth: reviewer, CommandID: uuid.New(), MerchantProfileID: profile,
			Channel: channel, Action: merchanteligibilityuc.ApproveAction,
		})
		require.NoError(t, err)
	}

	return fakeProviderMerchant{merchant: merchant, outlet: outlet, profile: profile, agreement: signedAgreement, scope: scope, manager: manager}
}

func refreshFakeProviderMerchant(
	t *testing.T, app *bootstrap.App, merchant model.ExternalMerchantID, version int64,
) {
	t.Helper()

	ctx := t.Context()
	// Deliver an actual Merchant lifecycle envelope through the real consumer
	// adapter. The fixture provides facts; only BNPL refreshes its projections.
	handler, err := merchantlifecycle.New(app.UseCases.MerchantReference, app.Infrastructure.FingerprintHasher)
	require.NoError(t, err)
	eventID := uuid.NewString()
	payload, err := json.Marshal(map[string]any{
		"event_id":          eventID,
		"event_type":        "merchant_updated",
		"schema_version":    1,
		"correlation_id":    uuid.NewString(),
		"occurred_at":       app.Infrastructure.Clock.Now().UTC(),
		"merchant_id":       merchant.String(),
		"aggregate_version": version,
	})
	require.NoError(t, err)
	err = handler.Handle(ctx, messaging.Message{
		Key:   []byte(merchant.String()),
		Value: payload,
		Headers: map[string][]byte{
			"x-event-id":       []byte(eventID),
			"x-event-type":     []byte("merchant_updated"),
			"x-aggregate-type": []byte("merchant"),
			"x-aggregate-id":   []byte(merchant.String()),
			"x-schema-version": []byte("1"),
		},
	})
	require.NoError(t, err)

}

func issueFakeProviderCommercialPolicies(
	t *testing.T,
	app *bootstrap.App,
	maker permission.AuthContext,
	reviewer permission.AuthContext,
	profile model.MerchantProfileID,
) {
	t.Helper()

	makeFakeProviderPolicy(
		t,
		app,
		maker,
		reviewer,
		merchantcommission.FamilyCode,
		"merchant_profile",
		profile.String(),
		`{"default_rate_bps":0,"channel_rates":{},"currency":"IRR"}`,
	)
	makeFakeProviderPolicy(
		t,
		app,
		maker,
		reviewer,
		settlementpolicy.FamilyCode,
		"merchant_profile",
		profile.String(),
		`{"installments":[{"month_offset":1,"day_of_month":10,"share_bps":10000}],"business_day_adjustment":"none"}`,
	)

}

type fakeAgreementParties struct {
	merchant    model.ExternalMerchantID
	profile     model.MerchantProfileID
	predecessor *model.AgreementID
	signer      permission.AuthContext
	maker       permission.AuthContext
	validator   permission.AuthContext
	reviewer    permission.AuthContext
}

func signFakeProviderAgreement(
	t *testing.T,
	app *bootstrap.App,
	merchantCtx context.Context,
	parties fakeAgreementParties,
	channels []model.PurchaseChannel,
	planIDs ...model.FinancingPlanID,
) model.AgreementID {
	t.Helper()

	ctx := t.Context()
	agreement := app.UseCases.Agreement
	code := "local_fake_" + uuid.New().String()[:8]
	template, err := agreement.CreateTemplate(ctx, agreementuc.CreateTemplateInput{
		CommandID: uuid.New(), Scope: parties.maker, Actor: parties.maker.SubjectID,
		Code: code, Name: "Local synthetic cooperation", AgreementType: model.MerchantCooperationAgreementType,
	})
	require.NoError(t, err)
	version, err := agreement.CreateVersion(ctx, agreementuc.CreateVersionInput{
		CommandID: uuid.New(), Scope: parties.maker, Actor: parties.maker.SubjectID, TemplateID: template.ID,
		HTMLBody: "<html><body><p>Synthetic development cooperation; no legal effect.</p></body></html>",
	})
	require.NoError(t, err)
	_, err = agreement.PublishVersion(ctx, agreementuc.PublishVersionInput{
		CommandID: uuid.New(), Scope: parties.reviewer, Actor: parties.reviewer.SubjectID, TemplateID: template.ID, Version: version.Version,
	})
	require.NoError(t, err)
	_, err = agreement.ActivateTemplate(ctx, agreementuc.ActivateTemplateInput{
		CommandID: uuid.New(), Scope: parties.reviewer, Actor: parties.reviewer.SubjectID, TemplateID: template.ID, Version: version.Version,
	})
	require.NoError(t, err)
	var change model.AgreementChangeKind
	if parties.predecessor != nil {
		change = model.ReplacementAgreementChange
	}

	issued, err := agreement.GenerateAgreement(ctx, agreementuc.GenerateInput{
		CommandID: uuid.New(), Actor: parties.maker.SubjectID, TemplateCode: code,
		AgreementType: model.MerchantCooperationAgreementType, MerchantProfileID: &parties.profile,
		PredecessorID: parties.predecessor, ChangeKind: change,
		GuaranteedLimitCurrency: model.IRRCurrency, RequiredAcceptanceCount: 1,
		MerchantTerms: agreementuc.MerchantTermsProposal{PlanIDs: planIDs, Channels: channels},
	})
	require.NoError(t, err)
	document, err := agreement.GetDocument(ctx, issued.Agreement.ID)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(document.Content, []byte("%PDF-")), "expected real rendered PDF")
	input := agreementuc.AcceptInput{
		CommandID: uuid.New(), AgreementID: issued.Agreement.ID, Signer: parties.signer.SubjectID,
		DocumentSHA256: document.SHA256, TemplateVersion: issued.Agreement.TemplateVersion,
	}
	signerCtx := permission.WithAuthContext(merchantCtx, parties.signer)
	_, err = app.UseCases.MerchantAgreement.Accept(signerCtx, parties.merchant, input)
	require.Error(t, err, "reference fixture must not manufacture legal signing authority")

	authority, err := agreement.SubmitSigningAuthority(
		permission.WithAuthContext(ctx, parties.maker),
		agreementuc.SubmitAuthorityInput{
			CommandID: uuid.New(), Signer: parties.signer.SubjectID,
			PartyType: model.MerchantAgreementPartyType, PartyID: parties.profile.UUID(),
			Title: "Local synthetic signatory", Scope: model.SigningScope{Version: 1, AgreementType: model.MerchantCooperationAgreementType},
			ValidFrom:      app.Infrastructure.Clock.Now().Add(-time.Minute),
			EvidenceSource: "synthetic-only", EvidenceReference: "local-fake-provider-evidence",
			EvidenceDocument: document.Content,
		},
	)
	require.NoError(t, err)
	_, err = agreement.ReviewSigningAuthority(
		permission.WithAuthContext(ctx, parties.validator),
		agreementuc.ReviewAuthorityInput{CommandID: uuid.New(), AuthorityID: authority.ID, Action: agreementuc.ValidateSigningAuthority},
	)
	require.NoError(t, err)
	_, err = agreement.ReviewSigningAuthority(
		permission.WithAuthContext(ctx, parties.reviewer),
		agreementuc.ReviewAuthorityInput{CommandID: uuid.New(), AuthorityID: authority.ID, Action: agreementuc.ApproveSigningAuthority},
	)
	require.NoError(t, err)
	accepted, err := app.UseCases.MerchantAgreement.Accept(signerCtx, parties.merchant, input)
	require.NoError(t, err)
	require.NotNil(t, accepted.Acceptance)
	require.Equal(t, model.ActiveAgreementStatus, accepted.Agreement.Status)

	return accepted.Agreement.ID
}

func makeFakeProviderPolicy(
	t *testing.T,
	app *bootstrap.App,
	maker permission.AuthContext,
	reviewer permission.AuthContext,
	family string,
	scope string,
	subject string,
	configJSON string,
) model.ManagedPolicyAssignment {
	t.Helper()

	ctx := t.Context()
	management := app.UseCases.PolicyManagement
	id := uuid.New()
	policy, err := management.CreatePolicy(ctx, policymanagementuc.DefinitionInput{
		ID:     id,
		Family: family,
		Code:   "local_fake_" + id.String()[:8],
		Name:   "Synthetic E2E configuration",
	}, maker.SubjectID.UUID())
	require.NoError(t, err)
	version, err := management.CreateVersion(ctx, policy.ID, policymanagementuc.VersionInput{
		ID: uuid.New(), CommandID: uuid.New(), Version: 1,
		Configuration: json.RawMessage(configJSON), Conditions: json.RawMessage("null"),
	}, maker.SubjectID.UUID())
	require.NoError(t, err)
	published, err := management.Publish(ctx, policy.ID, version.ID, policymanagementuc.PublishInput{
		CommandID: uuid.New(), ExpectedRevision: version.Revision, Reason: "local external provider E2E",
	}, reviewer.SubjectID.UUID())
	require.NoError(t, err)
	assignment, err := management.Activate(ctx, policymanagementuc.AssignmentInput{
		ID: uuid.New(), VersionID: published.ID, Reason: "local external provider E2E",
		Scope: scope, SubjectID: subject, Priority: 99, ValidFrom: app.Infrastructure.Clock.Now(),
	}, reviewer.SubjectID.UUID())
	require.NoError(t, err)

	return assignment
}

func localFakeProviderActor(perms ...permission.Permission) permission.AuthContext {
	codes := make([]string, 0, len(perms))
	for _, p := range perms {
		codes = append(codes, p.Code)
	}

	return permission.AuthContext{
		SubjectID: model.SubjectID(uuid.New()), TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()),
		Permissions: codes,
	}
}
