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
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	tracenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutprojection"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantpaymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	resti18n "github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n/builtin"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/paymentview"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/creditallocationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/customercredituc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// Used by the Merchant/Hosted OTP test fixtures, not Payment Link auth.
const fakeProviderCustomerMobile = "+989120000001"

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
		FixturesFile:   filepath.Join(root, "configs", "fakes", "financial-core.yaml"),
		PaymentBaseURL: "http://127.0.0.1:19081",
		InstallmentTTL: 15 * time.Minute,
	}
	cfg.External.Notification.Provider = "fake"
	cfg.External.Notification.Fake.FixturesFile = filepath.Join(root, "configs", "fakes", "notification.yaml")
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

func confirmOnboardedFakeProviderCheckout(t *testing.T, options ...func(*config.Config)) fakeProviderCheckoutFixture {
	t.Helper()

	db := newMerchantFreeDevelopmentDatabase(t)
	app := newFakeProviderApp(t, true, options...)
	engine := newFakeProviderEngine(t, app)
	ctx := fakeProviderCheckoutContext(t)
	merchantID, err := model.ParseExternalMerchantID("11111111-1111-4111-8111-111111111111")
	require.NoError(t, err)
	outlet, err := model.ParseExternalOutletID("33333333-3333-4333-8333-333333333333")
	require.NoError(t, err)
	channel := model.PaymentLinkPurchaseChannel
	onboarded, _, checker := onboardMerchantViaHTTP(
		t,
		app,
		engine,
		merchantID,
		outlet,
		nil,
		channel,
	)
	merchantHeaders := onboardingWorkspaceHeaders(onboarded.manager, onboarded.merchant, onboarded.scope)
	client := onboardingHTTP{t: t, router: engine}
	client.eligibilities(onboarded.profile, merchantHeaders, checker, channel)
	merchant := fakePartnerMerchantFixture{ctx: ctx, db: db, app: app, engine: engine, onboarded: onboarded}
	approveFakeCommercialTermsForChannel(t, merchant, channel)
	customer := prepareFakeProviderCheckoutCreditWithPolicy(
		ctx,
		t,
		app,
		db,
		onboarded.profile,
		false,
	)
	linkResponse := client.post(
		"/merchant/payment-links",
		withNewCommand(merchantHeaders),
		map[string]any{"external_outlet_id": onboarded.outlet},
		http.StatusCreated,
	)
	var link merchantpaymentlinkrs.CreateSuccessSchema
	client.decode(linkResponse, &link)
	require.NotEmpty(t, link.Data.PublicToken)
	require.Equal(t, channel, link.Data.PurchaseChannel)

	auth := authHeaders(
		customer.subjectID,
		permission.CheckoutSessionsReadSelf.Code,
		permission.CheckoutSessionsStartSelf.Code,
	)
	auth["Idempotency-Key"] = "fake-provider-checkout-create"
	base := "/api/v1/payment-links/"
	created := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: base + link.Data.PublicToken + "/checkout-sessions",
		auth: auth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`,
	})
	require.NotEmpty(t, created.Token)
	path := base + "checkout-sessions/" + created.Token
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
	require.NotNil(t, confirmed.Payment)
	require.Equal(t, paymentview.CheckoutID(contractID), confirmed.Payment.ID)
	require.NotEqual(t, attemptID.UUID(), confirmed.Payment.ID)
	require.Equal(t, "requires_customer_action", confirmed.Payment.Status)
	require.Equal(t, confirmed.RedirectURL, confirmed.Payment.RedirectURL)
	require.NotEmpty(t, invoiceID, "an actionable payment needs its own authoritative provider invoice")
	require.NotEqual(t, model.ActiveContractStatus, contractStatus, "provider redirect is not financial evidence")

	fc, ok := app.External.CheckoutPaymentClient.(*financialcorefake.Client)
	require.True(t, ok, "expected the runtime fake client")
	return fakeProviderCheckoutFixture{
		ctx: ctx, app: app, db: db, fc: fc, engine: engine, auth: auth, path: path,
		attemptID: attemptID, contractID: contractID, paymentIntentID: paymentIntentID, customerID: customer.id,
	}
}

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
	return prepareFakeProviderCheckoutBuyer(ctx, t, app, db, merchantProfileID, provisionCheckoutPolicy, true,
		"8b000001-0000-4000-8000-000000000001", "8a000001-0000-4000-8000-000000000001", "1000000014")
}

func prepareFakeProviderCheckoutBuyer(
	ctx context.Context,
	t *testing.T,
	app *bootstrap.App,
	db *pgxpool.Pool,
	merchantProfileID model.MerchantProfileID,
	provisionCheckoutPolicy, configureShared bool,
	subjectID, externalID, nationalCode string,
	beforeAllocation ...func(fakeProviderCheckoutCustomer),
) fakeProviderCheckoutCustomer {
	t.Helper()
	admin := localFakeProviderActor()
	reviewer := localFakeProviderActor()
	customerAuth := localFakeProviderActor()
	customerAuth.SubjectID = model.SubjectID(uuid.MustParse(subjectID))
	externalCustomer, err := model.ParseExternalCustomerID(externalID)
	require.NoError(t, err)

	if configureShared {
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

	}

	// First contact creates a profile through the actual credit use case; no
	// pre-activated credit or direct database write masks a wrong CRS binding.
	input := customercredituc.AssignInitialLimitInput{
		SubjectID:  customerAuth.SubjectID,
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

	// Observe the real denied state before the governed allocation is granted.
	for _, observe := range beforeAllocation {
		observe(fakeProviderCheckoutCustomer{id: customerID, externalID: externalCustomer, subjectID: customerAuth.SubjectID})
	}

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

	if configureShared {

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

	}

	eligibilities, err := app.UseCases.CreditAllocation.PutEligibility(
		ctx,
		uuid.New(),
		creditallocationuc.EligibilityInput{NationalCode: nationalCode},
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

// Allocate the second customer's independent monthly account using the same
// governed individual eligibility already established by the test setup.
func allocateSecondBuyerMonthlyCredit(t *testing.T, ctx context.Context, app *bootstrap.App, buyer fakeProviderCheckoutCustomer, nationalCode string) {
	t.Helper()
	admin := localFakeProviderActor()
	entries, err := app.UseCases.CreditAllocation.PutEligibility(ctx, uuid.New(), creditallocationuc.EligibilityInput{NationalCode: nationalCode}, admin.SubjectID.String())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	id := entries[0].ID
	_, err = app.UseCases.CreditAllocation.PutRule(ctx, creditallocationuc.RuleInput{Scope: model.IndividualCreditAllocationScope, EligibilityID: &id, Currency: model.IRRCurrency, CreditKind: model.PayNextMonthCreditKind, Strategy: model.FixedLimitCreditAllocationStrategy, FixedAmountMinor: 90_000_000}, admin.SubjectID.String())
	require.NoError(t, err)
	out, err := app.UseCases.CustomerCredit.AssignInitialLimit(ctx, customercredituc.AssignInitialLimitInput{SubjectID: buyer.subjectID, CreditKind: model.PayNextMonthCreditKind})
	require.NoError(t, err)
	require.NotNil(t, out.CreditLimit)
}

func TestE2E_FakeProviderCheckoutAndAuthoritativeActivation(t *testing.T) {
	fixture := confirmOnboardedFakeProviderCheckout(t)
	ctx, app, db := fixture.ctx, fixture.app, fixture.db
	attemptID, contractID, paymentIntentID := fixture.attemptID, fixture.contractID, fixture.paymentIntentID
	fc := fixture.fc
	var contractStatus model.ContractStatus

	logicalID := paymentview.CheckoutID(contractID)
	publicPath := "/api/v1/payments/" + logicalID.String()
	paymentAuth := withHeader(fixture.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsReadSelf.Code, permission.PaymentsStartSelf.Code}, ","))
	readPayment := func() checkoutprojection.PaymentSchema {
		t.Helper()
		response := callFakePartnerCheckout(t, fixture.engine, fakePartnerRequest{method: http.MethodGet, path: publicPath, headers: paymentAuth, status: http.StatusOK})
		var out struct {
			Data struct {
				Payment checkoutprojection.PaymentSchema `json:"payment"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &out))
		require.Equal(t, logicalID, out.Data.Payment.ID)
		require.Empty(t, out.Data.Payment.RedirectURL, "generic read does not grant checkout continuation")
		require.NotContains(t, response.Body.String(), paymentIntentID)
		return out.Data.Payment
	}
	// Point confirmations may have no Gateway tenant/context recorded. Never
	// infer either from the currently authenticated session or the owner.
	var tenant, contextID *string
	require.NoError(t, db.QueryRow(ctx, "SELECT tenant_id,context_id FROM bnpl.payment_attempts WHERE id=$1", attemptID).Scan(&tenant, &contextID))
	scoped := tenant != nil && contextID != nil && *tenant == fixture.auth[header.AuthTenantID] && *contextID == fixture.auth[header.AuthContextID]
	if scoped {
		require.Equal(t, "processing", readPayment().Status)
	} else {
		callFakePartnerCheckout(t, fixture.engine, fakePartnerRequest{method: http.MethodGet, path: publicPath, headers: paymentAuth, status: http.StatusNotFound})
	}
	for _, name := range []string{header.AuthSubjectID, header.AuthTenantID, header.AuthContextID} {
		foreign := withHeader(paymentAuth, name, uuid.NewString())
		callFakePartnerCheckout(t, fixture.engine, fakePartnerRequest{method: http.MethodGet, path: publicPath, headers: foreign, status: http.StatusNotFound})
	}
	current := callPaymentLinkAcceptance(t, fixture.engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: fixture.path, auth: fixture.auth, status: http.StatusOK,
	})
	require.NotNil(t, current.Payment)
	require.Equal(t, logicalID, current.Payment.ID)
	require.Empty(t, current.Payment.RedirectURL)
	require.Equal(t, "processing", current.Payment.Status)
	retryAuth := withHeader(paymentAuth, header.IdempotencyKey, uuid.NewString())
	if scoped {
		rejected := callFakePartnerCheckout(t, fixture.engine, fakePartnerRequest{method: http.MethodPost, path: publicPath + "/retry", headers: retryAuth, status: http.StatusConflict})
		require.Contains(t, rejected.Body.String(), "CHECKOUT_CONFIRMATION_REQUIRED")
	} else {
		callFakePartnerCheckout(t, fixture.engine, fakePartnerRequest{method: http.MethodPost, path: publicPath + "/retry", headers: retryAuth, status: http.StatusNotFound})
	}
	var attemptsBefore int
	require.NoError(t, db.QueryRow(ctx, "SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=$1", contractID).Scan(&attemptsBefore))
	require.Equal(t, 1, attemptsBefore, "generic retry cannot create a new checkout attempt")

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
	require.NotNil(t, finished.Payment)
	require.Equal(t, logicalID, finished.Payment.ID)
	require.Equal(t, "succeeded", finished.Payment.Status)
	if scoped {
		require.Equal(t, "succeeded", readPayment().Status)
	} else {
		callFakePartnerCheckout(t, fixture.engine, fakePartnerRequest{method: http.MethodGet, path: publicPath, headers: paymentAuth, status: http.StatusNotFound})
	}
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

	body := fmt.Sprintf(`{"expected_evaluation_generation":%d}`, generation)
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

// newMerchantFreeDevelopmentDatabase runs the official init-dev and migration
// CLI in a disposable PostgreSQL container. A checkout fixture must never
// inherit a merchant, its identities, terms, credentials, or permissions.
func newMerchantFreeDevelopmentDatabase(t *testing.T) *pgxpool.Pool {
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

	var merchantSeedRows int64
	err = db.QueryRow(t.Context(), `
		SELECT
			(SELECT count(*) FROM bnpl.merchant_profiles)
			+ (SELECT count(*) FROM bnpl.merchant_outlets)
			+ (SELECT count(*) FROM bnpl.merchant_pos_terminals)
			+ (SELECT count(*) FROM bnpl.merchant_return_destinations)
			+ (SELECT count(*) FROM bnpl.merchant_financing_eligibilities)
			+ (SELECT count(*) FROM bnpl.merchant_purchase_channel_eligibilities)
			+ (SELECT count(*) FROM bnpl.merchant_terminals)
			+ (SELECT count(*) FROM bnpl.merchant_terminal_credentials)
			+ (SELECT count(*) FROM bnpl.merchant_terminal_permissions)
			+ (SELECT count(*) FROM bnpl.merchant_payment_links)
	`).Scan(&merchantSeedRows)
	require.NoError(t, err)
	require.Zero(t, merchantSeedRows, "official init-dev must not provision any merchant business state")

	return db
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
