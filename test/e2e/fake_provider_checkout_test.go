//go:build e2e && development

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/financialcorefake"
	tracenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	resti18n "github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n/builtin"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/creditallocationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/customercredituc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

func configureFakeProviderPayment(t *testing.T, root string, cfg *config.Config) {
	t.Helper()

	cfg.External.Customer.Provider = "fake"
	cfg.External.Customer.Fake.FixturesFile = filepath.Join(
		root,
		"test",
		"e2e",
		"testdata",
		"fake_providers",
		"customers.yaml",
	)
	cfg.External.FinancialCore.Provider = "fake"
	cfg.External.FinancialCore.Fake = config.ExternalFinancialCoreFake{
		CheckoutOutcome: "pending",
		PaymentBaseURL:  "http://127.0.0.1:19081",
		InstallmentTTL:  15 * time.Minute,
	}
	cfg.External.Notification.Provider = "fake"
	cfg.External.Notification.Fake.Outcome = "accepted"
}

type fakeProviderCheckoutFixture struct {
	ctx             context.Context
	app             *bootstrap.App
	db              *pgxpool.Pool
	fc              *financialcorefake.Client
	engine          *gin.Engine
	auth            map[string]string
	path            string
	attemptID       model.PaymentAttemptID
	contractID      model.ContractID
	paymentIntentID string
	customerID      model.CustomerID
}

func confirmSeededFakeProviderCheckout(t *testing.T) fakeProviderCheckoutFixture {
	t.Helper()

	db := newSeededFakeCheckoutDatabase(t)
	app := newFakeProviderApp(t, true)
	onboarded := prepareSeededFakeCheckoutMerchant(t, app, db)
	ctx := fakeProviderCheckoutContext(t)
	customer := prepareFakeProviderCheckoutCredit(ctx, t, app, db, onboarded.profile)

	link, err := app.UseCases.MerchantPaymentLink.Create(ctx, merchantpaymentlinkuc.CreateInput{
		ExternalMerchantID: onboarded.merchant,
		ExternalOutletID:   onboarded.outlet,
		OutletScope:        onboarded.scope,
		IdempotencyKey:     "fake-provider-checkout-link",
	})
	require.NoError(t, err)

	engine := newFakeProviderEngine(t, app)

	auth := authHeaders(
		customer.subjectID,
		permission.CheckoutSessionsReadSelf.Code,
		permission.CheckoutSessionsStartSelf.Code,
	)
	auth[header.AuthMobileNumber] = fakeProviderCustomerMobile
	auth["Idempotency-Key"] = "fake-provider-checkout-create"
	base := "/api/v1/payment/links/"
	created := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: base + link.PublicToken + "/checkout/sessions",
		auth: auth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`,
	})
	require.NotEmpty(t, created.Token)
	path := base + "checkout/sessions/" + created.Token
	selected := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPut, path: path + "/selection", auth: auth, status: http.StatusOK,
		body: fmt.Sprintf(`{"credit_kind":"pay_in_installments","expected_evaluation_generation":%d}`, created.EvaluationGeneration),
	})
	require.NotNil(t, selected.Offer)
	confirmed := confirmFakeProviderCheckout(
		t,
		engine,
		db,
		auth,
		created.Token,
		path,
		selected.EvaluationGeneration,
	)
	require.True(t, confirmed.PaymentRequired)
	require.NotEmpty(t, confirmed.RedirectURL)

	var (
		attemptID       model.PaymentAttemptID
		contractID      model.ContractID
		contractStatus  model.ContractStatus
		paymentIntentID string
		invoiceID       string
	)
	err = db.QueryRow(ctx, `
		SELECT p.id, c.id, c.status, p.financial_payment_intent_id, c.financial_invoice_id
		FROM bnpl.checkout_sessions AS s
		JOIN bnpl.contracts AS c ON c.id = s.contract_id
		JOIN bnpl.payment_attempts AS p ON p.contract_id = c.id
        JOIN bnpl.customer_profiles AS cp ON cp.id = s.customer_id
		WHERE s.public_token = $1 AND cp.external_customer_id = $2 AND c.customer_id = $3
	`, created.Token, customer.externalID, customer.id).Scan(&attemptID, &contractID, &contractStatus, &paymentIntentID, &invoiceID)
	require.NoError(t, err)
	require.NotEmpty(t, invoiceID, "an actionable payment needs its own authoritative provider invoice")
	require.NotEqual(t, model.ActiveContractStatus, contractStatus, "provider redirect is not financial evidence")

	fc, ok := app.External.CheckoutPaymentClient.(*financialcorefake.Client)
	require.True(t, ok, "expected the runtime fake client")
	return fakeProviderCheckoutFixture{
		ctx: ctx, app: app, db: db, fc: fc, engine: engine, auth: auth, path: path,
		attemptID: attemptID, contractID: contractID, paymentIntentID: paymentIntentID, customerID: customer.id,
	}
}

const fakeProviderCustomerMobile = "+989120000001"

type fakeProviderCheckoutCustomer struct {
	id         model.CustomerID
	externalID model.ExternalCustomerID
	subjectID  model.SubjectID
}

func fakeProviderCheckoutContext(t *testing.T) context.Context {
	t.Helper()

	return trace.WithTraceID(trace.WithCorrelationID(t.Context(), uuid.NewString()), uuid.NewString())
}

const fakeProviderCheckoutPolicyJSON = `{"credit_kind":"pay_in_installments","financing_plan_codes":["pay_in_4_upfront"],` +
	`"decision_ttl_seconds":1800,"initial_payment_window_seconds":600,"max_financed_amount_minor":90000000,` +
	`"grace_period_days":3,"reminder_lead_days":3}`

func prepareFakeProviderCheckoutCredit(
	ctx context.Context,
	t *testing.T,
	app *bootstrap.App,
	db *pgxpool.Pool,
	merchantProfileID model.MerchantProfileID,
) fakeProviderCheckoutCustomer {
	t.Helper()

	return prepareFakeProviderCheckoutCreditWithPolicy(
		ctx,
		t,
		app,
		db,
		merchantProfileID,
		true,
	)
}

func prepareFakeProviderCheckoutCreditWithPolicy(
	ctx context.Context,
	t *testing.T,
	app *bootstrap.App,
	db *pgxpool.Pool,
	merchantProfileID model.MerchantProfileID,
	provisionCheckoutPolicy bool,
) fakeProviderCheckoutCustomer {
	t.Helper()

	admin := localFakeProviderActor()
	reviewer := localFakeProviderActor()
	customerAuth := localFakeProviderActor()
	const mobile = fakeProviderCustomerMobile
	const nationalCode = "1000000014"
	externalCustomer, err := model.ParseExternalCustomerID("8a000001-0000-4000-8000-000000000001")
	require.NoError(t, err)

	// Reset removes all configured allocation rules. Establish an explicit
	// closed public default through the administrative configuration command.
	disabled := false
	for _, kind := range []model.CreditKind{model.PayInInstallmentsCreditKind, model.PayNextMonthCreditKind} {
		_, err := app.UseCases.CreditAllocation.PutDefault(ctx, creditallocationuc.DefaultInput{
			CreditKind: kind,
			Currency:   model.IRRCurrency,
			Enabled:    &disabled,
		}, admin.SubjectID.String())
		require.NoError(t, err)
	}

	// First contact creates a profile through the actual credit use case; no
	// pre-activated credit or direct database write masks a wrong CRS binding.
	input := customercredituc.AssignInitialLimitInput{
		SubjectID:  customerAuth.SubjectID,
		MobileE164: mobile,
		CreditKind: model.PayInInstallmentsCreditKind,
	}
	first, err := app.UseCases.CustomerCredit.AssignInitialLimit(ctx, input)
	require.NoError(t, err)
	require.Nil(t, first.CreditLimit, "a fake reference alone must not grant credit")
	var (
		customerID            model.CustomerID
		ownerID               model.CreditOwnerID
		persistedNationalCode string
	)
	err = db.QueryRow(ctx, `
		SELECT p.id, p.credit_owner_id, o.national_code
		FROM bnpl.customer_profiles AS p
		JOIN bnpl.credit_owners AS o ON o.id = p.credit_owner_id
		WHERE p.external_customer_id = $1 AND p.external_subject_id = $2
	`, externalCustomer, customerAuth.SubjectID.AsExternalSubjectID()).Scan(&customerID, &ownerID, &persistedNationalCode)
	require.NoError(t, err)
	require.NotEqual(t, customerID.UUID(), externalCustomer.UUID())
	require.Equal(t, nationalCode, persistedNationalCode)

	makeFakeProviderPolicy(
		t,
		app,
		admin,
		reviewer,
		initialcreditlimit.FamilyCode,
		"credit_owner",
		ownerID.String(),
		`{"default_amount_minor":90000000,"max_amount_minor":90000000,"valid_days":30}`,
	)
	if provisionCheckoutPolicy {
		makeFakeProviderPolicy(
			t,
			app,
			admin,
			reviewer,
			configuredcheckout.FamilyCode,
			"merchant_profile",
			merchantProfileID.String(),
			fakeProviderCheckoutPolicyJSON,
		)
	}

	makeFakeProviderPolicy(
		t,
		app,
		admin,
		reviewer,
		customerfinancingfee.FamilyCode,
		"merchant_profile",
		merchantProfileID.String(),
		`{"first_installment_rate_bps":0,"subsequent_installment_rate_bps":0,"currency":"IRR"}`,
	)
	// Stamp every offered installment with an effective real Collections
	// policy. Scope is global for this family, so close this test's
	// assignment before another E2E case starts.
	collectionsConfig, err := json.Marshal(collectionsv3.New(app.Infrastructure.Clock.BusinessLocation()).Configuration())
	require.NoError(t, err)
	collectionsAssignment := makeFakeProviderPolicy(
		t,
		app,
		admin,
		reviewer,
		collectionsv3.FamilyCode,
		"global",
		"*",
		string(collectionsConfig),
	)
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := app.UseCases.PolicyManagement.Expire(
			cleanupCtx,
			collectionsAssignment.ID,
			policymanagementuc.ExpireInput{
				CommandID:  uuid.New(),
				ValidUntil: app.Infrastructure.Clock.Now(),
				Reason:     "finish local Fake Provider acceptance",
			},
			reviewer.SubjectID.UUID(),
		)
		require.NoError(t, err)
	})

	eligibilities, err := app.UseCases.CreditAllocation.PutEligibility(
		ctx,
		uuid.New(),
		creditallocationuc.EligibilityInput{NationalCode: nationalCode, MobileE164: mobile},
		admin.SubjectID.String(),
	)
	require.NoError(t, err)
	require.Len(t, eligibilities, 1)
	eligibilityID := eligibilities[0].ID
	_, err = app.UseCases.CreditAllocation.PutRule(ctx, creditallocationuc.RuleInput{
		Scope:            model.IndividualCreditAllocationScope,
		EligibilityID:    &eligibilityID,
		Currency:         model.IRRCurrency,
		CreditKind:       model.PayInInstallmentsCreditKind,
		Strategy:         model.FixedLimitCreditAllocationStrategy,
		FixedAmountMinor: 90_000_000,
	}, admin.SubjectID.String())
	require.NoError(t, err)
	assigned, err := app.UseCases.CustomerCredit.AssignInitialLimit(ctx, input)
	require.NoError(t, err)
	require.NotNil(t, assigned.CreditLimit, "credit must come from the governed allocation, not from a fixture")

	return fakeProviderCheckoutCustomer{id: customerID, externalID: externalCustomer, subjectID: customerAuth.SubjectID}
}

func TestE2E_FakeProviderCheckoutAndAuthoritativeActivation(t *testing.T) {
	fixture := confirmSeededFakeProviderCheckout(t)
	ctx, app, db := fixture.ctx, fixture.app, fixture.db
	attemptID, contractID, paymentIntentID := fixture.attemptID, fixture.contractID, fixture.paymentIntentID
	fc := fixture.fc
	var contractStatus model.ContractStatus

	observer := app.UseCases.FinancialCorePaymentResult
	inFlight, err := observer.RecoverByGetPaymentStatus(
		ctx,
		financialcorepaymentresultuc.RecoverByGetPaymentStatusInput{PaymentAttemptID: attemptID},
	)
	require.ErrorIs(t, err, financialcorepaymentresultuc.ErrPaymentStillInFlight)
	require.True(t, inFlight.StillInFlight)
	require.NoError(t, fc.SetCheckoutOutcome(paymentIntentID, checkoutpayment.SucceededPaymentStatus))

	// Deliver the authoritative result through the same configured consumer
	// registry as runtime. The harness replaces only the broker transport.
	registry, err := app.RegisterConsumers()
	require.NoError(t, err)
	topic := app.Config.PaymentResultsTopic()
	publisher := fakeProviderPaymentPublisher(func(publishCtx context.Context, destination string, msg messaging.Message) error {
		require.Equal(t, topic, destination)
		require.Equal(t, topic, msg.Topic)
		return registry.Handle(publishCtx, msg)
	})
	require.NoError(t, fc.PublishPaymentResult(ctx, publisher, topic, paymentIntentID))
	require.NoError(t, fc.PublishPaymentResult(ctx, publisher, topic, paymentIntentID))

	var inboxStatus string
	var failureCode *string
	err = db.QueryRow(ctx, `
		SELECT status, failure_code FROM bnpl.integration_inbox
		WHERE consumer_name = $1 AND external_reference = $2
	`, model.FinancialCorePaymentResultInboxConsumerName, paymentIntentID).Scan(&inboxStatus, &failureCode)
	require.NoError(t, err)
	require.Equal(t, "processed", inboxStatus, "payment evidence processing failure: %v", failureCode)

	var attemptState model.PaymentAttemptState
	err = db.QueryRow(ctx, "SELECT state FROM bnpl.payment_attempts WHERE id = $1", attemptID).Scan(&attemptState)
	require.NoError(t, err)
	require.Equal(t, model.SucceededPaymentAttemptState, attemptState)
	var entitlement *string
	err = db.QueryRow(ctx, "SELECT status, financial_merchant_entitlement_id FROM bnpl.contracts WHERE id = $1", contractID).
		Scan(&contractStatus, &entitlement)
	require.NoError(t, err)
	require.Equal(t, model.ActiveContractStatus, contractStatus)
	require.NotNil(t, entitlement)
	require.NotEmpty(t, *entitlement)
	finished := callPaymentLinkAcceptance(t, fixture.engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: fixture.path, auth: fixture.auth, status: http.StatusOK,
	})
	require.Equal(t, model.CompletedCheckoutSessionStatus, finished.Status)
}

type fakeProviderPaymentPublisher func(context.Context, string, messaging.Message) error

func (p fakeProviderPaymentPublisher) Publish(ctx context.Context, topic string, msg messaging.Message) error {
	return p(ctx, topic, msg)
}

func (fakeProviderPaymentPublisher) Close() error {
	return nil
}

func confirmFakeProviderCheckout(
	t *testing.T,
	engine *gin.Engine,
	db *pgxpool.Pool,
	auth map[string]string,
	token string,
	path string,
	generation int,
) paymentLinkAcceptanceData {
	t.Helper()

	body := fmt.Sprintf(`{"evaluation_generation":%d}`, generation)
	request := httptest.NewRequest(http.MethodPost, path+"/confirm", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	for name, value := range auth {
		request.Header.Set(name, value)
	}

	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		var status, step string
		var lastError *string
		err := db.QueryRow(t.Context(), `
			SELECT g.status, g.current_step, g.last_error
			FROM bnpl.saga_instances AS g
			JOIN bnpl.checkout_sessions AS s ON g.subject_id = s.id::text
			WHERE s.public_token = $1 AND g.saga_type = 'checkout_confirmation'
			ORDER BY g.created_at DESC LIMIT 1
		`, token).Scan(&status, &step, &lastError)
		if err == nil && lastError != nil {
			t.Logf("synthetic confirm Saga status=%s step=%s error=%s", status, step, *lastError)
		}
	}

	require.Equal(t, http.StatusOK, response.Code)
	var out struct {
		Data paymentLinkAcceptanceData `json:"data"`
	}
	err := json.Unmarshal(response.Body.Bytes(), &out)
	require.NoError(t, err)

	return out.Data
}

// newSeededFakeCheckoutDatabase runs the unmodified official init-dev (full
// 000_dev.sql) and migration CLI in a second disposable PostgreSQL container.
// This covers checkout using explicitly provisioned commercial terms without
// injecting or updating business rows in Go.
func newSeededFakeCheckoutDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()

	for _, key := range []string{
		"E2E_POSTGRES_DSN", "POSTGRES_DSN", "POSTGRES_HOST", "POSTGRES_PORT",
		"POSTGRES_DB", "POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_ADMIN_PGPASS",
		"POSTGRES_MIGRATOR_PGPASS", "POSTGRES_NORMAL_PGPASS", "POSTGRES_PROVISION_NORMAL_PASSWORD",
	} {
		t.Setenv(key, os.Getenv(key))
	}

	root, err := repositoryRoot()
	require.NoError(t, err)
	require.NotEmpty(t, e2eAdminBinaryPath)
	cleanup, err := setupDB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cleanup()) })

	admin := applicationProcess{adminPath: e2eAdminBinaryPath}
	require.NoError(t, admin.initSchema(root))
	require.NoError(t, admin.migrate(root))
	db, err := openTestDB(t.Context())
	require.NoError(t, err)
	t.Cleanup(db.Close)

	return db
}

func prepareSeededFakeCheckoutMerchant(
	t *testing.T, app *bootstrap.App, db *pgxpool.Pool,
) fakeProviderMerchant {
	t.Helper()

	ctx := t.Context()
	merchant, err := model.ParseExternalMerchantID("27afba8d-9fa8-400d-853a-fdf35619ad3a")
	require.NoError(t, err)
	outlet, err := model.ParseExternalOutletID("ededbdfd-8da6-4990-a6ce-f0ba821485e8")
	require.NoError(t, err)

	var profile model.MerchantProfileID
	err = db.QueryRow(ctx, `
		SELECT m.id
		FROM bnpl.merchant_profiles AS m
		JOIN bnpl.merchant_outlets AS o ON o.merchant_profile_id = m.id
		WHERE m.external_merchant_id = $1 AND o.external_outlet_id = $2
			AND m.status = 'active' AND m.currencies ? 'IRR' AND m.funding_models ? 'platform_funded'
			AND m.max_amount_minor >= 10000000 AND m.max_tenure_months >= 4
	`, merchant, outlet).Scan(&profile)
	require.NoError(t, err, "checkout requires the tracked development merchant terms")

	ref, err := app.External.MerchantReferenceClient.GetMerchant(ctx, merchant)
	require.NoError(t, err)
	refreshFakeProviderMerchant(t, app, merchant, ref.AggregateVersion)

	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	merchantCtx := permission.WithMerchantWorkspace(ctx, permission.MerchantWorkspace{MerchantID: merchant, Scope: scope})
	manager := localFakeProviderActor(permission.MerchantPurchaseChannelEligibilitiesRequestMerchant)
	maker := localFakeProviderActor(permission.SigningAuthoritiesManageAny)
	validator := localFakeProviderActor(permission.SigningAuthoritiesReviewAny)
	reviewer := localFakeProviderActor(permission.SigningAuthoritiesReviewAny)
	signer := localFakeProviderActor(permission.AgreementsAcceptMerchant)
	channels := []model.PurchaseChannel{model.PaymentLinkPurchaseChannel}
	issueFakeProviderCommercialPolicies(t, app, maker, reviewer, profile)
	signFakeProviderAgreement(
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
		model.FinancingPlanID(financingplanfixture.PayIn4UpfrontPlanID),
	)
	eligibility := app.UseCases.MerchantEligibility
	_, err = eligibility.RequestChannel(merchantCtx, merchanteligibilityuc.RequestChannelInput{
		Auth: manager, CommandID: uuid.New(), Channel: model.PaymentLinkPurchaseChannel,
	})
	require.NoError(t, err)
	_, err = eligibility.DecideChannel(ctx, merchanteligibilityuc.DecideChannelInput{
		Auth: reviewer, CommandID: uuid.New(), MerchantProfileID: profile,
		Channel: model.PaymentLinkPurchaseChannel, Action: merchanteligibilityuc.ApproveAction,
	})
	require.NoError(t, err)

	return fakeProviderMerchant{merchant: merchant, outlet: outlet, profile: profile, scope: scope, manager: manager}
}

func newFakeProviderEngine(t *testing.T, app *bootstrap.App) *gin.Engine {
	t.Helper()

	language, err := builtin.New(resti18n.LocaleENUS)
	require.NoError(t, err)
	engine := gin.New()
	engine.Use(middleware.TraceID(tracenoop.New()), middleware.Language(language, resti18n.LocaleENUS))
	engine.Use(func(c *gin.Context) {
		c.Next()
		if c.Writer.Status() >= http.StatusInternalServerError && c.Errors.Last() != nil {
			t.Logf("%s %s: %v", c.Request.Method, c.FullPath(), c.Errors.Last().Err)
		}
	})
	require.NoError(t, app.RegisterRoutes(engine))

	return engine
}
