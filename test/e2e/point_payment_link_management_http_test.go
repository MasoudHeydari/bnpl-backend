//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantpaymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/paymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

func TestE2E_PointPaymentLinkManagementHTTP(t *testing.T) {
	fx := activatePublishedPointLinkFixture(t)
	manage := fx.manageHeaders
	read := fx.readHeaders
	assertPublicPublication := func(token string) {
		response := fx.getJSON(t, "/api/v1/payment-links/"+token, nil, http.StatusOK)
		var resolved struct{ Data map[string]any }
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &resolved))
		require.Equal(t, false, resolved.Data["preview_only"])
		require.NotContains(t, resolved.Data, "external_outlet_id")
	}
	selected := onboardingWorkspaceHeaders(fx.manager, fx.merchant, model.MerchantOutletScope{
		Kind:      model.SelectedMerchantOutlets,
		OutletIDs: []model.ExternalOutletID{model.ExternalOutletID(uuid.New())},
	})

	listed := fx.getJSON(t, "/api/v1/merchant/payment-links?acceptance_point_id="+fx.point.String(), read, http.StatusOK)
	var list merchantpaymentlinkrs.ListSuccessSchema
	require.NoError(t, json.Unmarshal(listed.Body.Bytes(), &list))
	require.Len(t, list.Data, 1)
	require.Equal(t, fx.linkID, list.Data[0].LinkID)
	require.NotNil(t, list.Data[0].PointID)
	require.Equal(t, fx.point, *list.Data[0].PointID)
	require.False(t, list.Data[0].PreviewOnly)
	require.Contains(t, listed.Body.String(), `"preview_only":false`)
	require.Nil(t, list.Data[0].ExternalOutletID)
	require.NotContains(t, listed.Body.String(), "payment_link_token")

	got := fx.getJSON(t, "/api/v1/merchant/payment-links/"+fx.linkID.String(), read, http.StatusOK)
	var current merchantpaymentlinkrs.GetSuccessSchema
	require.NoError(t, json.Unmarshal(got.Body.Bytes(), &current))
	require.Equal(t, fx.linkID, current.Data.LinkID)
	require.False(t, current.Data.PreviewOnly)
	require.Contains(t, got.Body.String(), `"preview_only":false`)
	require.Equal(t, fx.revision, current.Data.ActivationRevision)
	require.NotContains(t, got.Body.String(), "payment_link_token")

	fx.getJSON(t, "/api/v1/merchant/payment-links?acceptance_point_id="+fx.point.String(), selected, http.StatusForbidden)
	fx.getJSON(t, "/api/v1/merchant/payment-links/"+fx.linkID.String(), selected, http.StatusForbidden)

	assertPublicPublication(fx.publicToken)

	rotateKey := uuid.NewString()
	rotated := fx.postJSON(
		t,
		"/merchant/payment-links/"+fx.linkID.String()+"/rotate",
		withHeader(manage, header.IdempotencyKey, rotateKey),
		map[string]any{"grace_period_seconds": 1800},
		http.StatusCreated,
	)
	var first merchantpaymentlinkrs.RotateSuccessSchema
	require.NoError(t, json.Unmarshal(rotated.Body.Bytes(), &first))
	require.NotEmpty(t, first.Data.PublicToken)
	require.NotEqual(t, fx.publicToken, first.Data.PublicToken)
	require.False(t, first.Data.PreviewOnly)
	require.Contains(t, rotated.Body.String(), `"preview_only":false`)
	require.NotNil(t, first.Data.PointID)
	require.Equal(t, fx.point, *first.Data.PointID)
	require.Equal(t, fx.revision, first.Data.ActivationRevision)
	require.NotNil(t, first.Data.Retiring)
	require.Equal(t, fx.linkID, first.Data.Retiring.LinkID)
	require.False(t, first.Data.Replayed)

	replayed := fx.postJSON(
		t,
		"/merchant/payment-links/"+fx.linkID.String()+"/rotate",
		withHeader(manage, header.IdempotencyKey, rotateKey),
		map[string]any{"grace_period_seconds": 1800},
		http.StatusOK,
	)
	var replay merchantpaymentlinkrs.RotateSuccessSchema
	require.NoError(t, json.Unmarshal(replayed.Body.Bytes(), &replay))
	require.Equal(t, first.Data.PublicToken, replay.Data.PublicToken)
	require.True(t, replay.Data.Replayed)
	require.False(t, replay.Data.PreviewOnly)
	require.Contains(t, replayed.Body.String(), `"preview_only":false`)

	assertPublicPublication(fx.publicToken)
	assertPublicPublication(first.Data.PublicToken)

	history := fx.getJSON(t, "/api/v1/merchant/payment-links/"+first.Data.LinkID.String()+"/history", read, http.StatusOK)
	var versions merchantpaymentlinkrs.HistorySuccessSchema
	require.NoError(t, json.Unmarshal(history.Body.Bytes(), &versions))
	require.Len(t, versions.Data, 2)
	for _, version := range versions.Data {
		require.False(t, version.PreviewOnly)
	}
	require.NotContains(t, history.Body.String(), "payment_link_token")
	require.Contains(t, history.Body.String(), `"preview_only":false`)

	revoked := fx.postJSON(
		t,
		"/merchant/payment-links/"+first.Data.LinkID.String()+"/revoke",
		manage,
		nil,
		http.StatusOK,
	)
	var revoke merchantpaymentlinkrs.RevokeSuccessSchema
	require.NoError(t, json.Unmarshal(revoked.Body.Bytes(), &revoke))
	require.Equal(t, fx.linkID, revoke.Data.RootLinkID)
	require.NotEmpty(t, revoke.Data.RevokedIDs)
	require.False(t, revoke.Data.RevokedAt.IsZero())

	again := fx.postJSON(
		t,
		"/merchant/payment-links/"+first.Data.LinkID.String()+"/revoke",
		manage,
		nil,
		http.StatusOK,
	)
	var replayRevoke merchantpaymentlinkrs.RevokeSuccessSchema
	require.NoError(t, json.Unmarshal(again.Body.Bytes(), &replayRevoke))
	require.Equal(t, revoke.Data.RevokedIDs, replayRevoke.Data.RevokedIDs)
	require.Equal(t, revoke.Data.RevokedAt.UTC(), replayRevoke.Data.RevokedAt.UTC())

	callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: "/api/v1/payment-links/" + fx.publicToken, status: http.StatusNotFound,
	})
	callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: "/api/v1/payment-links/" + first.Data.PublicToken, status: http.StatusNotFound,
	})

	afterRevoke := fx.getJSON(t, "/api/v1/merchant/payment-links?acceptance_point_id="+fx.point.String(), read, http.StatusOK)
	var empty merchantpaymentlinkrs.ListSuccessSchema
	require.NoError(t, json.Unmarshal(afterRevoke.Body.Bytes(), &empty))
	require.Empty(t, empty.Data)

	historyAfter := fx.getJSON(t, "/api/v1/merchant/payment-links/"+fx.linkID.String()+"/history", read, http.StatusOK)
	require.NoError(t, json.Unmarshal(historyAfter.Body.Bytes(), &versions))
	require.Len(t, versions.Data, 2)
	for _, version := range versions.Data {
		require.False(t, version.PreviewOnly)
	}
	require.NotContains(t, historyAfter.Body.String(), "payment_link_token")
	require.Contains(t, historyAfter.Body.String(), `"preview_only":false`)

	reissued := fx.postJSON(
		t,
		"/merchant/payment-links",
		withNewCommand(manage),
		map[string]any{"acceptance_point_id": fx.point, "expected_activation_revision": fx.revision},
		http.StatusCreated,
	)
	var created merchantpaymentlinkrs.CreateSuccessSchema
	require.NoError(t, json.Unmarshal(reissued.Body.Bytes(), &created))
	require.NotEmpty(t, created.Data.PublicToken)
	require.False(t, created.Data.PreviewOnly)
	require.Contains(t, reissued.Body.String(), `"preview_only":false`)

	zero := fx.postJSON(
		t,
		"/merchant/payment-links/"+created.Data.LinkID.String()+"/rotate",
		withNewCommand(manage),
		map[string]any{"grace_period_seconds": 0},
		http.StatusCreated,
	)
	var immediate merchantpaymentlinkrs.RotateSuccessSchema
	require.NoError(t, json.Unmarshal(zero.Body.Bytes(), &immediate))
	require.Nil(t, immediate.Data.Retiring)
	callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: "/api/v1/payment-links/" + created.Data.PublicToken, status: http.StatusNotFound,
	})
	assertPublicPublication(immediate.Data.PublicToken)
}

type publishedPointLinkFixture struct {
	app           *bootstrap.App
	db            *pgxpool.Pool
	fc            *financialcorefake.Client
	profile       model.MerchantProfileID
	engine        *gin.Engine
	client        onboardingHTTP
	merchant      model.ExternalMerchantID
	point         model.MerchantAcceptancePointID
	plan          model.FinancingPlanID
	planVersion   model.FinancingPlanVersionID
	linkID        model.MerchantPaymentLinkID
	annexID       model.AgreementID
	annexValidTo  *time.Time
	publicToken   string
	revision      int64
	manager       permission.AuthContext
	manageHeaders map[string]string
	readHeaders   map[string]string
}

func (fx publishedPointLinkFixture) getJSON(
	t *testing.T,
	path string,
	headers map[string]string,
	status int,
) *httptest.ResponseRecorder {
	t.Helper()

	return callFakePartnerCheckout(t, fx.client.router, fakePartnerRequest{
		method: http.MethodGet, path: path, headers: headers, status: status,
	})
}

func (fx publishedPointLinkFixture) postJSON(
	t *testing.T,
	path string,
	headers map[string]string,
	body map[string]any,
	status int,
) *httptest.ResponseRecorder {
	t.Helper()

	return fx.client.post(path, headers, body, status)
}

func activatePublishedPointLinkFixture(t *testing.T, planCodes ...string) publishedPointLinkFixture {
	t.Helper()
	return activatePublishedPointLinkFixtureWithValidity(t, 0, planCodes...)
}

// The dedicated Annex draft API does not currently accept a validity window.
// An expiry fixture supplies the initial repository Create parameter before
// insertion. The actual database prohibits changing that legal material even
// on a persisted draft. Issue/accept/activate remain real application commands.
func activatePublishedPointLinkFixtureWithValidity(t *testing.T, validity time.Duration, planCodes ...string) publishedPointLinkFixture {
	t.Helper()

	return activatePublishedPointLinkFixtureConfigured(t, validity, nil, planCodes...)
}

func activatePublishedPointLinkFixtureConfigured(t *testing.T, validity time.Duration, option func(*config.Config), planCodes ...string) publishedPointLinkFixture {
	t.Helper()
	return activatePublishedPointLinkFixtureWithClock(t, validity, nil, option, planCodes...)
}

func activatePublishedPointLinkFixtureWithClock(t *testing.T, validity time.Duration, clk *adapterclock.Fixed, option func(*config.Config), planCodes ...string) publishedPointLinkFixture {
	t.Helper()
	db := newMerchantFreeDevelopmentDatabase(t)
	base := fakeProviderCheckoutContext(t)
	app := newFakeProviderApp(t, true, func(cfg *config.Config) {
		cfg.Usecases.MerchantSettlement.FinancialCoreFeeEnabled = true
		if option != nil {
			option(cfg)
		}
	})
	if clk != nil {
		useFakeProviderTestClock(t, app, clk)
	}
	if validity > 0 {
		app.Repos.Agreement = expiringAnnexFixtureRepository{Agreement: app.Repos.Agreement, validity: validity}
		var err error
		app.UseCases, err = app.NewUseCases()
		require.NoError(t, err)
	}
	merchant, err := model.ParseExternalMerchantID("11111111-1111-4111-8111-111111111111")
	require.NoError(t, err)

	now := app.Infrastructure.Clock.Now().UTC()
	createdAt, selectedAt := now.Add(-2*time.Minute), now.Add(-time.Minute)
	app.External.MerchantSalesChannels = pointCheckoutMerchantFixture{
		SalesChannelReferenceClient: app.External.MerchantSalesChannels,
		reference:                   testPointCheckoutChannel(merchant, app.Infrastructure.Clock.Now().UTC()),
	}
	app.External.MerchantReferenceClient = pointLinkMerchantReferenceFixture{
		ReferenceClient:             app.External.MerchantReferenceClient,
		SalesChannelReferenceClient: app.External.MerchantSalesChannels,
	}
	fc, ok := app.External.CheckoutPaymentClient.(*financialcorefake.Client)
	require.True(t, ok)
	destinationID := model.ExternalSettlementDestinationID(uuid.New())
	app.External.CheckoutPaymentClient = pointCheckoutFCFixture{
		Client: app.External.CheckoutPaymentClient,
		read: func(_ context.Context, _ model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
			return model.SettlementDestinationReference{
				ID: destinationID, Version: 2,
				ObservedAt: app.Infrastructure.Clock.Now().UTC(),
			}, nil
		},
	}
	engine := newFakeProviderEngine(t, app)
	client := onboardingHTTP{t: t, router: engine}
	admin := localFakeProviderActor(permission.AgreementsManageAny)
	ctx := permission.WithAuthContext(base, admin)
	ref, err := app.External.MerchantReferenceClient.GetMerchant(ctx, merchant)
	require.NoError(t, err)
	draft, err := model.NewMerchantOnboardingDraft(
		model.MerchantOnboardingDraftID(uuid.New()), merchant, admin.SubjectID, createdAt,
	)
	require.NoError(t, err)
	drafts := merchantonboardingdraftrp.New()
	channel, err := testPointCheckoutChannel(merchant, selectedAt).BindingSnapshot()
	require.NoError(t, err)
	_, err = db.Exec(ctx, `
		INSERT INTO bnpl.merchant_profiles (external_merchant_id,display_name,status,currencies,risk_tier,
		  max_tenure_months,jurisdiction,created_at,updated_at)
		VALUES ($1,'Synthetic merchant','pending_review','["IRR"]','high',0,'IR',$2,$2)`,
		merchant, createdAt)
	require.NoError(t, err)

	err = app.Pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			draftsQ := drafts.Tx(tx)
			if _, insertErr := draftsQ.Insert(ctx, draft); insertErr != nil {
				return insertErr
			}

			selected, selectErr := draftsQ.SelectChannel(ctx, repo.MerchantOnboardingDraftSelection{
				DraftID: draft.ID, Owner: merchant, ExpectedRevision: draft.Revision, ChannelID: channel.ID,
				Observation: channel, Actor: admin.SubjectID, At: selectedAt,
			})
			if selectErr != nil {
				return selectErr
			}

			individual, registered, no := model.IndividualMerchantType, model.CompletedBaseRegistration, false
			submission, prepareErr := selected.PrepareInitialSubmission(selected.Revision, model.InitialMerchantRegistrationFacts{
				Owner: merchant, MerchantType: &individual, BaseRegistration: &registered, HasPhysicalOutlet: &no,
				MerchantVersion: ref.AggregateVersion, ObservedAt: selectedAt,
			}, channel)
			if prepareErr != nil {
				return prepareErr
			}

			sealed, sealErr := draftsQ.Seal(ctx, submission, admin.SubjectID, now)
			draft = sealed
			return sealErr
		})
	})
	require.NoError(t, err)

	agreements := app.UseCases.Agreement
	tmpl, err := agreements.CreateTemplate(ctx, agreementuc.CreateTemplateInput{
		CommandID: uuid.New(), Code: "master_point_link_http", AgreementType: model.MerchantMasterAgreementType,
		Name: "Synthetic Master", Actor: admin.SubjectID,
	})
	require.NoError(t, err)
	version, err := agreements.CreateVersion(ctx, agreementuc.CreateVersionInput{
		CommandID: uuid.New(), TemplateID: tmpl.ID, Actor: admin.SubjectID,
		HTMLBody: "<html lang=\"fa\" dir=\"rtl\"><body><h1>قرارداد اصلی آزمایشی</h1><p>{{.Party.name}}</p></body></html>",
	})
	require.NoError(t, err)
	_, err = agreements.PublishVersion(ctx, agreementuc.PublishVersionInput{
		CommandID: uuid.New(), TemplateID: tmpl.ID, Version: version.Version, Actor: admin.SubjectID,
	})
	require.NoError(t, err)
	_, err = agreements.ActivateTemplate(ctx, agreementuc.ActivateTemplateInput{
		CommandID: uuid.New(), TemplateID: tmpl.ID, Version: version.Version, Actor: admin.SubjectID,
	})
	require.NoError(t, err)

	var issued struct {
		Data struct {
			ID     model.AgreementID `json:"id"`
			SHA    string            `json:"document_sha256"`
			Status string            `json:"status"`
		}
	}
	client.decode(client.post("/admin/master-agreements/issue", onboardingCommand(admin), map[string]any{
		"external_merchant_id": merchant, "application_id": draft.ID, "expected_draft_revision": draft.Revision, "template_code": tmpl.Code,
	}, http.StatusCreated), &issued)

	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	signer := localFakeProviderActor(permission.AgreementsAcceptMerchant)
	signer.SubjectID = model.SubjectID(ref.ContractingSubjectID.UUID())
	consentID := uuid.New()
	client.post(
		"/merchant/master-agreements/"+issued.Data.ID.String()+"/accept",
		withHeader(onboardingWorkspaceHeaders(signer, merchant, scope), header.IdempotencyKey, consentID.String()),
		map[string]any{
			"accepted": true, "template_id": tmpl.ID, "template_version": version.Version, "document_sha256": issued.Data.SHA,
		},
		http.StatusOK,
	)
	client.post(
		"/admin/master-agreements/"+issued.Data.ID.String()+"/activate",
		onboardingCommand(admin),
		map[string]any{"consent_command_id": consentID},
		http.StatusOK,
	)

	var profileID model.MerchantProfileID
	require.NoError(t, db.QueryRow(ctx, "SELECT id FROM bnpl.merchant_profiles WHERE external_merchant_id=$1", merchant).Scan(&profileID))

	point := model.MerchantAcceptancePointID(uuid.New())
	_, err = db.Exec(ctx, `
		INSERT INTO bnpl.merchant_acceptance_points (id,merchant_profile_id,external_merchant_id,
		  external_sales_channel_id,sales_channel_kind,sales_channel_status,reference_version,destination_revision,observed_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		point,
		profileID,
		merchant,
		channel.ID,
		channel.Kind,
		channel.Status,
		channel.ReferenceVersion,
		channel.DestinationRevision,
		channel.ObservedAt,
	)
	require.NoError(t, err)

	planCode := ""
	if len(planCodes) > 0 {
		planCode = planCodes[0]
	}
	var plan model.FinancingPlanID
	var planVersion model.FinancingPlanVersionID
	require.NoError(t, db.QueryRow(ctx, `
		SELECT p.id, v.id FROM bnpl.financing_plans p JOIN bnpl.financing_plan_versions v
		  ON v.plan_id=p.id AND v.version=p.current_version
		WHERE p.status='active' AND v.published_at IS NOT NULL AND ($1 = '' OR p.code=$1) ORDER BY p.code LIMIT 1`,
		planCode,
	).Scan(&plan, &planVersion))
	grant := localFakeProviderActor(permission.MerchantFinancingEligibilitiesManageAny, permission.MerchantPurchaseChannelEligibilitiesManageAny)
	client.post("/admin/merchant/onboarding/acceptance-points/eligibility", onboardingCommand(grant), map[string]any{
		"external_merchant_id": merchant, "acceptance_point_id": point, "financing_plan_id": plan, "financing_plan_version_id": planVersion, "status": "approved",
	}, http.StatusOK)
	seedAnnexProvisioningPolicy(t, ctx, app)
	seedAnnexPointPolicy(t, ctx, app, point, merchantcommission.FamilyCode, `{"default_rate_bps":123,"channel_rates":{},"currency":"IRR"}`)
	seedAnnexPointPolicy(t, ctx, app, point, merchantsettlement.FamilyCode,
		`{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`,
	)

	annexTemplate, err := agreements.CreateTemplate(ctx, agreementuc.CreateTemplateInput{
		CommandID: uuid.New(), Code: "point_annex_link_http", AgreementType: model.AcceptancePointCommercialAnnexAgreementType,
		Name: "Synthetic point Annex", Actor: admin.SubjectID,
	})
	require.NoError(t, err)
	annexBody, err := agreements.CreateVersion(ctx, agreementuc.CreateVersionInput{
		CommandID: uuid.New(), TemplateID: annexTemplate.ID, Actor: admin.SubjectID,
		HTMLBody: "<html lang=\"fa\" dir=\"rtl\"><body><h1>پیوست آزمایشی نقطهٔ پذیرش</h1><p>{{.Party.name}}</p></body></html>",
	})
	require.NoError(t, err)
	_, err = agreements.PublishVersion(ctx, agreementuc.PublishVersionInput{
		CommandID: uuid.New(), TemplateID: annexTemplate.ID, Version: annexBody.Version, Actor: admin.SubjectID,
	})
	require.NoError(t, err)
	_, err = agreements.ActivateTemplate(ctx, agreementuc.ActivateTemplateInput{
		CommandID: uuid.New(), TemplateID: annexTemplate.ID, Version: annexBody.Version, Actor: admin.SubjectID,
	})
	require.NoError(t, err)

	var annex struct {
		Data struct {
			ID              model.AgreementID         `json:"id"`
			TemplateID      model.AgreementTemplateID `json:"template_id"`
			TemplateVersion int                       `json:"template_version"`
			SHA             string                    `json:"document_sha256"`
		}
	}
	client.decode(client.post("/admin/acceptance-point-annexes", onboardingCommand(admin), map[string]any{
		"merchant_profile_id": profileID, "acceptance_point_id": point, "master_agreement_id": issued.Data.ID,
		"financing_plan_id": plan, "financing_plan_version_id": planVersion, "expected_approval_revision": 1, "template_code": annexTemplate.Code,
	}, http.StatusOK), &annex)
	var annexValidTo *time.Time
	if validity > 0 {
		require.NoError(t, db.QueryRow(ctx, `SELECT valid_to FROM bnpl.agreements WHERE id=$1 AND status='draft'`, annex.Data.ID).Scan(&annexValidTo))
		require.NotNil(t, annexValidTo, "the original draft must have an immutable validity window")
	}
	client.decode(client.post("/admin/acceptance-point-annexes/"+annex.Data.ID.String()+"/issue", onboardingCommand(admin), nil, http.StatusOK), &annex)
	annexConsent := uuid.New()
	client.post(
		"/merchant/acceptance-point-annexes/"+annex.Data.ID.String()+"/accept",
		withHeader(onboardingWorkspaceHeaders(signer, merchant, scope), header.IdempotencyKey, annexConsent.String()),
		map[string]any{
			"accepted": true, "template_id": annex.Data.TemplateID, "template_version": annex.Data.TemplateVersion,
			"document_sha256": annex.Data.SHA,
		},
		http.StatusOK,
	)
	client.post(
		"/admin/acceptance-point-annexes/"+annex.Data.ID.String()+"/activate",
		onboardingCommand(admin),
		map[string]any{"consent_command_id": annexConsent},
		http.StatusOK,
	)

	manager := localFakeProviderActor(
		permission.MerchantParticipationsSubmitMerchant,
		permission.MerchantPaymentLinksManageMerchant,
		permission.MerchantPaymentLinksReadMerchant,
	)
	manageHeaders := onboardingWorkspaceHeaders(manager, merchant, scope)
	var activated struct {
		Data struct {
			Revision int64  `json:"revision"`
			Status   string `json:"status"`
		}
	}
	client.decode(client.post(
		"/merchant/acceptance-points/"+point.String()+"/activate",
		withNewCommand(manageHeaders),
		map[string]any{"expected_revision": 0},
		http.StatusOK,
	), &activated)
	require.Equal(t, "active", activated.Data.Status)
	require.Positive(t, activated.Data.Revision)

	created := client.post(
		"/merchant/payment-links",
		withNewCommand(manageHeaders),
		map[string]any{"acceptance_point_id": point, "expected_activation_revision": activated.Data.Revision},
		http.StatusCreated,
	)
	var issuedLink merchantpaymentlinkrs.CreateSuccessSchema
	client.decode(created, &issuedLink)
	require.NotEmpty(t, issuedLink.Data.PublicToken)
	require.False(t, issuedLink.Data.PreviewOnly)
	require.NotNil(t, issuedLink.Data.PointID)
	require.Equal(t, point, *issuedLink.Data.PointID)

	reader := localFakeProviderActor(permission.MerchantPaymentLinksReadMerchant)
	return publishedPointLinkFixture{
		app: app, db: db, fc: fc, profile: profileID,
		engine:        engine,
		client:        client,
		merchant:      merchant,
		point:         point,
		plan:          plan,
		planVersion:   planVersion,
		linkID:        issuedLink.Data.LinkID,
		annexID:       annex.Data.ID,
		annexValidTo:  annexValidTo,
		publicToken:   issuedLink.Data.PublicToken,
		revision:      activated.Data.Revision,
		manager:       manager,
		manageHeaders: manageHeaders,
		readHeaders:   onboardingWorkspaceHeaders(reader, merchant, scope),
	}
}

// expiringAnnexFixtureRepository only supplies fixture data on initial Create.
// It delegates every write, query, validation, receipt and lock to the real
// PostgreSQL repository. It does not change a signed document or status.
type expiringAnnexFixtureRepository struct {
	repo.Agreement
	validity time.Duration
}

func (r expiringAnnexFixtureRepository) Tx(tx repo.Tx) repo.AgreementTxQueryer {
	return expiringAnnexFixtureQueryer{AgreementTxQueryer: r.Agreement.Tx(tx), validity: r.validity}
}

type expiringAnnexFixtureQueryer struct {
	repo.AgreementTxQueryer
	validity time.Duration
}

func (q expiringAnnexFixtureQueryer) Create(ctx context.Context, params repo.CreateAgreementParams) (model.Agreement, error) {
	if params.AgreementType == model.AcceptancePointCommercialAnnexAgreementType && params.Status == model.DraftAgreementStatus && params.ValidTo == nil {
		deadline := params.CreatedAt.Add(q.validity)
		params.ValidTo = &deadline
	}
	return q.AgreementTxQueryer.Create(ctx, params)
}

// pointLinkMerchantReferenceFixture supplies the commercial registration facts
// Point activation requires. The shared fake merchant payload omits them.
type pointLinkMerchantReferenceFixture struct {
	extmerchant.ReferenceClient
	extmerchant.SalesChannelReferenceClient
}

func (f pointLinkMerchantReferenceFixture) GetMerchant(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
) (extmerchant.MerchantRef, error) {
	ref, err := f.ReferenceClient.GetMerchant(ctx, merchantID)
	if err != nil {
		return extmerchant.MerchantRef{}, err
	}

	if ref.MerchantType == nil {
		individual := model.IndividualMerchantType
		ref.MerchantType = &individual
	}

	if ref.BaseRegistration == nil {
		completed := model.CompletedBaseRegistration
		ref.BaseRegistration = &completed
	}

	if ref.HasPhysicalOutlet == nil {
		no := false
		ref.HasPhysicalOutlet = &no
	}

	return ref, nil
}

// delayedPointClassifier uses the real Checkout UseCase and production HTTP
// resource with a barrier in this test adapter only. It stops after the first
// real PostgreSQL observation, before the HTTP resource invokes Confirm.
// A missing predecessor fence would try fresh admission (unconfigured here),
// producing a service unavailable error instead of the required conflict.
type delayedPointClassifier struct {
	paymentlinkrs.PointBuyerCheckout
	checkout *checkoutsessionuc.UseCase
	sources  checkoutsessionuc.PointCommitmentSources
	observed chan *checkoutsessionuc.PointConfirmationObservation
	release  chan struct{}
	result   chan error
}

func (d delayedPointClassifier) Inspect(
	ctx context.Context,
	in paymentlinkrs.PointBuyerSession,
) (checkoutsessionuc.GetPaymentLinkSessionOutput, error) {
	out, err := d.checkout.InspectPublishedPointCheckoutSession(ctx, checkoutsessionuc.PublishedPointCheckoutSessionInput{
		Token: in.Token, Subject: in.Subject, LinkToken: in.LinkToken,
	})
	if err != nil {
		return out, err
	}

	select {
	case d.observed <- out.PointConfirmationObservation:
	case <-ctx.Done():
		return checkoutsessionuc.GetPaymentLinkSessionOutput{}, ctx.Err()
	}
	select {
	case <-d.release:
		return out, nil
	case <-ctx.Done():
		return checkoutsessionuc.GetPaymentLinkSessionOutput{}, ctx.Err()
	}
}

func (d delayedPointClassifier) Confirm(
	ctx context.Context,
	in paymentlinkrs.PointBuyerSession,
	generation int,
	command uuid.UUID,
) (checkoutsessionuc.ConfirmOutput, error) {
	_, err := d.checkout.ConfirmPublishedPointCheckoutSession(
		ctx,
		d.sources,
		checkoutsessionuc.PublishedPointCheckoutSessionInput{
			Token: in.Token, Subject: in.Subject, LinkToken: in.LinkToken,
			ConfirmationObservation: in.ConfirmationObservation,
		},
		"",
		generation,
		command,
	)
	d.result <- err
	return checkoutsessionuc.ConfirmOutput{}, err
}

// Exercise the actual authenticated Point route from published link through
// definitive failure, explicit replacement, authoritative success and sale.
func TestE2E_PublishedPointCheckoutRetriesAfterDefinitiveFailure(t *testing.T) {
	t.Run("unchanged_agreement", func(t *testing.T) { testPublishedPointCheckoutRetry(t, false) })
	t.Run("terminated_annex", func(t *testing.T) { testPublishedPointCheckoutRetry(t, true) })
}

func testPublishedPointCheckoutRetry(t *testing.T, terminateAnnex bool) {
	fx := activatePublishedPointLinkFixture(t, "pay_in_4_upfront")
	ctx := fakeProviderCheckoutContext(t)
	customer := prepareFakeProviderCheckoutCredit(ctx, t, fx.app, fx.db, fx.profile)
	auth := authHeaders(customer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code)
	auth[header.IdempotencyKey] = uuid.NewString()
	base := "/api/v1/payment-links/"
	created := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: base + fx.publicToken + "/checkout-sessions", auth: auth,
		status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`,
	})
	require.NotEmpty(t, created.Token)
	path := base + "checkout-sessions/" + created.Token
	selected := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodPut, path: path + "/selection", auth: auth, status: http.StatusOK,
		body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, fx.planVersion.String(), created.EvaluationGeneration),
	})
	require.NotNil(t, selected.Offer)
	require.Equal(t, "approved", string(selected.Offer.Outcome), "%+v", selected.Offer.Reason)
	firstKey := uuid.NewString()
	body := fmt.Sprintf(`{"expected_evaluation_generation":%d}`, selected.EvaluationGeneration)
	auth[header.IdempotencyKey] = firstKey
	confirmed := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: body,
	})
	require.True(t, confirmed.PaymentRequired)
	require.NotEmpty(t, confirmed.RedirectURL)

	var contract model.ContractID
	var firstAttempt model.PaymentAttemptID
	var intent string
	require.NoError(t, fx.db.QueryRow(ctx, `
SELECT c.id, p.id, p.financial_payment_intent_id
FROM bnpl.checkout_sessions s JOIN bnpl.contracts c ON c.id=s.contract_id
JOIN bnpl.payment_attempts p ON p.contract_id=c.id WHERE s.public_token=$1`, created.Token).Scan(&contract, &firstAttempt, &intent))
	registry, err := fx.app.RegisterConsumers()
	require.NoError(t, err)
	topic := fx.app.Config.PaymentResultsTopic()
	publisher := fakeProviderPaymentPublisher(func(publishCtx context.Context, destination string, msg messaging.Message) error {
		require.Equal(t, topic, destination)
		return registry.Handle(publishCtx, msg)
	})
	require.NoError(t, fx.fc.SetCheckoutOutcome(intent, checkoutpayment.FailedPaymentStatus))
	require.NoError(t, fx.fc.PublishPaymentResult(ctx, publisher, topic, intent))
	get := fx.getJSON(t, path, auth, http.StatusOK)
	var state struct{ Data map[string]any }
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &state))
	require.Equal(t, "open", state.Data["status"])
	require.Equal(t, true, state.Data["payment_retry_available"])
	require.Equal(t, false, state.Data["new_commitment_allowed"])

	require.NotContains(t, state.Data, "retry_payment_token")
	require.NotContains(t, strings.ToLower(get.Body.String()), "pointconfirmationobservation")
	require.NotContains(t, strings.ToLower(get.Body.String()), "point_confirmation_observation")
	require.NotContains(t, strings.ToLower(get.Body.String()), "current_attempt_id")
	require.NotContains(t, strings.ToLower(get.Body.String()), "currentattemptid")
	retryBody := fmt.Sprintf(`{"expected_evaluation_generation":%d}`, selected.EvaluationGeneration)
	if terminateAnnex {
		// Apply the ordinary governed lifecycle action; consent receipts stay
		// immutable but no new financial attempt may rely on the ended Annex.
		admin := localFakeProviderActor(permission.AgreementsManageAny)
		fx.client.post(
			"/admin/agreements/"+fx.annexID.String()+"/terminate",
			onboardingCommand(admin),
			map[string]any{"command_id": uuid.NewString()},
			http.StatusOK,
		)
		var status model.AgreementStatus
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT status FROM bnpl.agreements WHERE id=$1`, fx.annexID).Scan(&status))
		require.Equal(t, model.TerminatedAgreementStatus, status)
		auth[header.IdempotencyKey] = uuid.NewString()
		callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
			method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusConflict, body: retryBody,
		})
		var attempts, successes, claims int
		var entitlementExists bool
		var exposure int64
		require.NoError(t, fx.db.QueryRow(ctx, `
SELECT (SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=c.id),
       (SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=c.id AND state='succeeded'),
       (SELECT count(*) FROM bnpl.credit_owner_checkout_claims WHERE checkout_session_id=s.id AND released_at IS NULL),
       c.financial_merchant_entitlement_id IS NOT NULL,a.exposure_amount_minor
FROM bnpl.contracts c JOIN bnpl.checkout_sessions s ON s.contract_id=c.id
JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE c.id=$1`, contract).Scan(
			&attempts, &successes, &claims, &entitlementExists, &exposure,
		))
		require.Equal(t, 1, attempts)
		require.Zero(t, successes)
		require.Equal(t, 1, claims)
		require.False(t, entitlementExists)
		require.Zero(t, exposure)
		return
	}

	// A third concurrent HTTP request pauses at an even earlier boundary:
	// the initial Point classification lookup has read failed A, but the
	// Confirm use case has not yet started its second ownership read.
	delayed := delayedPointClassifier{
		checkout: fx.app.UseCases.CheckoutSession,
		sources:  checkoutsessionuc.PointCommitmentSources{Contracts: fx.app.UseCases.Contract},
		observed: make(chan *checkoutsessionuc.PointConfirmationObservation, 1),
		release:  make(chan struct{}),
		result:   make(chan error, 1),
	}
	classifierEngine := gin.New()
	paymentlinkrs.RegisterCustomer(
		classifierEngine.Group("/api/v1", middleware.AuthContext().Attach()),
		fx.app.UseCases.MerchantPaymentLink,
		fx.app.UseCases.CheckoutSession,
		paymentlinkrs.RegisterOptions{PointCheckout: delayed},
	)
	classifierCtx, cancelClassifier := context.WithCancel(ctx)
	defer cancelClassifier()
	classifierRequest := httptest.NewRequestWithContext(classifierCtx, http.MethodPost, path+"/confirm", strings.NewReader(retryBody))
	classifierRequest.Header.Set("Content-Type", "application/json")
	for name, value := range auth {
		classifierRequest.Header.Set(name, value)
	}
	classifierRequest.Header.Set(header.IdempotencyKey, uuid.NewString())
	classifierDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		classifierEngine.ServeHTTP(rec, classifierRequest)
		classifierDone <- rec
	}()
	select {
	case observed := <-delayed.observed:
		require.NotNil(t, observed)
		require.True(t, observed.FinancialClaim)
		require.NotNil(t, observed.CurrentAttemptID)
		require.Equal(t, firstAttempt, *observed.CurrentAttemptID)
	case <-time.After(20 * time.Second):
		t.Fatal("Point HTTP classification barrier never observed A")
	}

	// Pause two independent requests after they both selected A internally.
	barriers := make(chan chan struct{}, 2)
	fx.app.UseCases.Contract.BeforeTerminalCheckoutPaymentReplacement = func(ctx context.Context) error {
		release := make(chan struct{})
		select {
		case barriers <- release:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	startConfirm := func(key string) <-chan *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path+"/confirm", strings.NewReader(retryBody))
		req.Header.Set("Content-Type", "application/json")
		for name, value := range auth {
			req.Header.Set(name, value)
		}
		req.Header.Set(header.IdempotencyKey, key)
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { rec := httptest.NewRecorder(); fx.engine.ServeHTTP(rec, req); done <- rec }()
		return done
	}
	waitBarrier := func() chan struct{} {
		select {
		case release := <-barriers:
			return release
		case <-time.After(20 * time.Second):
			t.Fatal("point retry barrier not reached")
			return nil
		}
	}
	secondKey := uuid.NewString()
	winner := startConfirm(secondKey)
	releaseWinner := waitBarrier()
	loser := startConfirm(uuid.NewString())
	releaseLoser := waitBarrier()
	close(releaseWinner)
	var response *httptest.ResponseRecorder
	select {
	case response = <-winner:
	case <-time.After(20 * time.Second):
		t.Fatal("point retry winner stalled")
	}
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var retried struct {
		Data paymentLinkAcceptanceData `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &retried))
	require.NotEmpty(t, retried.Data.RedirectURL)
	auth[header.IdempotencyKey] = secondKey
	replayed := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: retryBody,
	})
	require.Equal(t, retried.Data.RedirectURL, replayed.RedirectURL)
	var secondAttempt model.PaymentAttemptID
	var secondIntent string
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT id, financial_payment_intent_id FROM bnpl.payment_attempts WHERE contract_id=$1 AND id<>$2`, contract, firstAttempt).Scan(&secondAttempt, &secondIntent))
	require.NotEqual(t, firstAttempt, secondAttempt)
	require.NotEqual(t, intent, secondIntent)
	require.NoError(t, fx.fc.SetCheckoutOutcome(secondIntent, checkoutpayment.FailedPaymentStatus))
	require.NoError(t, fx.fc.PublishPaymentResult(ctx, publisher, topic, secondIntent))
	close(releaseLoser)
	select {
	case response := <-loser:
		require.Equal(t, http.StatusConflict, response.Code, response.Body.String())
	case <-time.After(20 * time.Second):
		t.Fatal("point retry loser stalled")
	}
	fx.app.UseCases.Contract.BeforeTerminalCheckoutPaymentReplacement = nil
	// Control experiment: omitting the prior observation selects the latest
	// failed B and reaches the (intentionally unconfigured) admission gate.
	// Carrying A below must instead conflict before any fresh admission.
	_, withoutObservation := fx.app.UseCases.CheckoutSession.ConfirmPublishedPointCheckoutSession(
		ctx,
		delayed.sources,
		checkoutsessionuc.PublishedPointCheckoutSessionInput{
			Token:   model.CheckoutSessionToken(created.Token),
			Subject: customer.subjectID.AsExternalSubjectID(),
		},
		"",
		selected.EvaluationGeneration,
		uuid.New(),
	)
	require.True(t, cerr.IsCode(withoutObservation, cerr.CodeServiceUnavailable), "%v", withoutObservation)
	close(delayed.release)
	select {
	case response := <-classifierDone:
		require.Equal(t, http.StatusConflict, response.Code, response.Body.String())
		require.ErrorContains(t, <-delayed.result, "point checkout retry predecessor differs")
	case <-time.After(20 * time.Second):
		t.Fatal("Point classifier retry stalled")
	}
	// Known K1 remains bound to B; initial command remains bound to A.
	for _, key := range []string{firstKey, secondKey} {
		auth[header.IdempotencyKey] = key
		callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
			method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusConflict, body: retryBody,
		})
	}
	var countAfterReplay int
	require.NoError(t, fx.db.QueryRow(ctx, "SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=$1", contract).Scan(&countAfterReplay))
	require.Equal(t, 2, countAfterReplay)

	// A never-before-seen client command may now target definitively failed B.
	thirdKey := uuid.NewString()
	auth[header.IdempotencyKey] = thirdKey
	third := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: retryBody,
	})
	require.NotEmpty(t, third.RedirectURL)
	var thirdAttempt model.PaymentAttemptID
	var thirdIntent string
	require.NoError(t, fx.db.QueryRow(ctx, "SELECT id, financial_payment_intent_id FROM bnpl.payment_attempts WHERE contract_id=$1 AND retry_of_attempt_id=$2", contract, secondAttempt).Scan(&thirdAttempt, &thirdIntent))
	require.NotEqual(t, secondAttempt, thirdAttempt)
	require.NotEqual(t, secondIntent, thirdIntent)
	require.NoError(t, fx.fc.SetCheckoutOutcome(thirdIntent, checkoutpayment.SucceededPaymentStatus))
	require.NoError(t, fx.fc.PublishPaymentResult(ctx, publisher, topic, thirdIntent))
	require.NoError(t, fx.fc.PublishPaymentResult(ctx, publisher, topic, thirdIntent))

	var status model.ContractStatus
	var sessionStatus model.CheckoutSessionStatus
	var attempts, successful, claims int
	var exposure int64
	require.NoError(t, fx.db.QueryRow(ctx, `
SELECT c.status,s.status,
(SELECT count(*) FROM bnpl.payment_attempts p WHERE p.contract_id=c.id),
(SELECT count(*) FROM bnpl.payment_attempts p WHERE p.contract_id=c.id AND p.state='succeeded'),
(SELECT count(*) FROM bnpl.credit_owner_checkout_claims cc WHERE cc.checkout_session_id=s.id AND cc.released_at IS NULL),
a.exposure_amount_minor
FROM bnpl.contracts c JOIN bnpl.checkout_sessions s ON s.contract_id=c.id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id
WHERE c.id=$1 AND c.financial_merchant_entitlement_id IS NOT NULL`, contract).Scan(&status, &sessionStatus, &attempts, &successful, &claims, &exposure))
	require.Equal(t, model.ActiveContractStatus, status)
	require.Equal(t, model.CompletedCheckoutSessionStatus, sessionStatus)
	require.Equal(t, 3, attempts)
	require.Equal(t, 1, successful)
	require.Zero(t, claims)
	require.Positive(t, exposure)

	// All commands must replay the accomplished purchase, not offer payment again.
	for _, command := range []struct{ key, input string }{{firstKey, body}, {secondKey, retryBody}, {thirdKey, retryBody}} {
		auth[header.IdempotencyKey] = command.key
		replay := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{
			method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: command.input,
		})
		require.Equal(t, model.CompletedCheckoutSessionStatus, replay.Status)
		require.False(t, replay.PaymentRequired)
		require.Empty(t, replay.RedirectURL)
	}

	var replayAttempts, replaySuccessful, replayClaims int
	var replayExposure int64
	require.NoError(t, fx.db.QueryRow(ctx, `
SELECT (SELECT count(*) FROM bnpl.payment_attempts p WHERE p.contract_id=c.id),
(SELECT count(*) FROM bnpl.payment_attempts p WHERE p.contract_id=c.id AND p.state='succeeded'),
(SELECT count(*) FROM bnpl.credit_owner_checkout_claims cc WHERE cc.checkout_session_id=s.id AND cc.released_at IS NULL),
a.exposure_amount_minor
FROM bnpl.contracts c JOIN bnpl.checkout_sessions s ON s.contract_id=c.id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id
WHERE c.id=$1 AND s.public_token=$2`, contract, created.Token).Scan(&replayAttempts, &replaySuccessful, &replayClaims, &replayExposure))
	require.Equal(t, attempts, replayAttempts)
	require.Equal(t, successful, replaySuccessful)
	require.Equal(t, claims, replayClaims)
	require.Equal(t, exposure, replayExposure)
}
