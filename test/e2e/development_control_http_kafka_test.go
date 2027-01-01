//go:build e2e && development

package e2e_test

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	notificationfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/notification/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/devcontrol"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/creditallocationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/customercredituc"
)

func TestE2E_DevelopmentControlHTTPWithKafka(t *testing.T) {
	broker := startEarlyPaymentBroker(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	var tokenBytes [32]byte
	_, err = rand.Read(tokenBytes[:])
	require.NoError(t, err)
	token := base64.RawURLEncoding.EncodeToString(tokenBytes[:])
	merchant := prepareFakePartnerMerchant(t, func(cfg *config.Config) {
		configureDevelopmentControlBroker(cfg, listener.Addr().String(), token, broker)
	})
	approveFakePartnerCommercialTerms(t, merchant)
	terminal := provisionFakePartnerTerminal(t, merchant.engine, merchant.onboarded)
	business := httptest.NewServer(merchant.engine)
	t.Cleanup(business.Close)
	headers := map[string]string{
		header.TerminalID: terminal.TerminalID.String(),
		header.APIKey:     terminal.APIKey,
	}
	callDevelopmentControlBusiness(t, business, fakePartnerRequest{
		method:  http.MethodPut,
		path:    "/api/v1/partner/return-destinations/synthetic-return",
		headers: headers,
		body:    `{"return_url":"http://127.0.0.1:3100/complete"}`,
		status:  http.StatusOK,
	})

	registry, err := merchant.app.RegisterConsumers()
	require.NoError(t, err)

	control := startDevelopmentControlHTTP(t, merchant, listener)
	cases := []struct {
		outcome      string
		provider     checkoutpayment.PaymentStatus
		attempt      model.PaymentAttemptState
		mobile       string
		nationalCode string
	}{
		{"failure", checkoutpayment.FailedPaymentStatus, model.FailedPaymentAttemptState, fakeProviderCustomerMobile, ""},
		{"cancel", checkoutpayment.CanceledPaymentStatus, model.CanceledPaymentAttemptState, "+989120000002", "1000000028"},
		{"expire", checkoutpayment.ExpiredPaymentStatus, model.FailedPaymentAttemptState, "+989120000003", "1000000036"},
	}
	var deliveries <-chan earlyPaymentDelivery
	var stop func()
	for _, tc := range cases {
		t.Run(tc.outcome, func(t *testing.T) {
			if tc.nationalCode != "" {
				prepareDevelopmentControlCustomer(t, merchant, tc.mobile, tc.nationalCode)
			}

			payment := startDevelopmentControlPayment(
				t,
				merchant,
				business,
				control,
				headers,
				tc.outcome,
				tc.mobile,
			)
			control.paymentOutcome(t, payment.controlPath, tc.outcome, http.StatusAccepted)
			if deliveries == nil {
				// The response is queued in Kafka, but BNPL has not run its consumer.
				require.Equal(t, payment.before, readFakeCheckoutRecoveryState(t, payment.fixture))
				callDevelopmentControlBusiness(t, business, payment.verify)
				deliveries, stop = broker.subscribe(control.owner, registry.Handle)
			}

			delivery := awaitDevelopmentControlDelivery(t, deliveries)
			require.Eventually(t, func() bool {
				return broker.committedOffset(t) == delivery.message.Offset+1
			}, 15*time.Second, 100*time.Millisecond)
			after := readFakeCheckoutRecoveryState(t, payment.fixture)
			require.NotEqual(t, model.ActiveContractStatus, after.contractStatus)
			require.Equal(t, tc.attempt, after.attemptState)
			require.Equal(t, payment.before.installmentStatus, after.installmentStatus)
			require.Zero(t, after.paidAmount)
			require.Zero(t, after.increaseCount)
			require.Zero(t, after.activationCount)
			require.Equal(t, payment.before.exposure, after.exposure)
			control.assertStatus(t, payment.controlPath, tc.provider)
			callDevelopmentControlBusiness(t, business, payment.verify)
		})
	}

	require.NotNil(t, stop)
	stop()
	t.Run("success", func(t *testing.T) {
		const mobile = "+989120000004"
		prepareDevelopmentControlCustomer(t, merchant, mobile, "1000000044")
		payment := startDevelopmentControlPayment(
			t,
			merchant,
			business,
			control,
			headers,
			"success",
			mobile,
		)
		control.paymentOutcome(t, payment.controlPath, "success", http.StatusAccepted)
		require.Equal(t, payment.before, readFakeCheckoutRecoveryState(t, payment.fixture))
		callDevelopmentControlBusiness(t, business, payment.verify)
		deliveries, stop = broker.subscribe(control.owner, registry.Handle)
		first := awaitDevelopmentControlDelivery(t, deliveries)
		paid := readFakeCheckoutRecoveryState(t, payment.fixture)
		require.Equal(t, model.ActiveContractStatus, paid.contractStatus)
		require.Equal(t, model.SucceededPaymentAttemptState, paid.attemptState)
		require.Equal(t, model.PaidInstallmentStatus, paid.installmentStatus)
		require.Positive(t, paid.paidAmount)
		require.Positive(t, paid.amountIncreased)
		require.Equal(t, payment.before.exposure+paid.amountIncreased, paid.exposure)
		require.Equal(t, 1, paid.increaseCount)
		require.Equal(t, 1, paid.activationCount)
		require.Zero(t, paid.recoveryInboxCount)

		control.paymentOutcome(t, payment.controlPath, "success", http.StatusAccepted)
		replay := awaitDevelopmentControlDelivery(t, deliveries)
		require.Equal(t, first.message.Value, replay.message.Value)
		require.Eventually(t, func() bool {
			return broker.committedOffset(t) == replay.message.Offset+1
		}, 15*time.Second, 100*time.Millisecond)
		control.paymentOutcome(t, payment.controlPath, "failure", http.StatusConflict)
		control.assertStatus(t, payment.controlPath, checkoutpayment.SucceededPaymentStatus)
		require.Equal(t, paid, readFakeCheckoutRecoveryState(t, payment.fixture))

		payment.verify.status = http.StatusOK
		response := callDevelopmentControlBusiness(t, business, payment.verify)
		var verified checkoutsessionrs.VerifyByMerchantSuccessSchema
		require.NoError(t, json.Unmarshal(response, &verified))
		require.Equal(t, model.CompletedCheckoutSessionStatus, verified.Data.Status)
		require.Equal(t, "devcontrol-success", verified.Data.MerchantOrderID)
		var processed int
		err := merchant.db.QueryRow(merchant.ctx, `
			SELECT count(*) FROM bnpl.integration_inbox
			WHERE external_reference = $1 AND source_service = 'financial-core' AND status = 'processed'
		`, payment.fixture.paymentIntentID).Scan(&processed)
		require.NoError(t, err)
		require.Equal(t, 1, processed)
		require.Equal(t, paid, readFakeCheckoutRecoveryState(t, payment.fixture))
	})
	if stop != nil {
		stop()
	}
}

func configureDevelopmentControlBroker(
	cfg *config.Config,
	address string,
	token string,
	broker earlyPaymentBroker,
) {
	cfg.Runtime.DevelopmentControl = config.DevelopmentControl{
		Enabled: true, ListenAddress: address, Token: model.NewSecret(token),
	}
	bus := &cfg.Infrastructure.Messaging
	bus.Provider = messaging.KafkaProvider
	bus.Kafka.Brokers = []string{broker.addr}
	bus.Kafka.ClientID = "bnpl-devcontrol-e2e"
	bus.Kafka.GroupID = broker.groupID
	bus.Kafka.Producer = config.Producer{RequiredAcks: -1, ReturnSuccesses: true, MaxRetries: 3}
	bus.Kafka.Topics = config.Topics{
		PaymentResults: broker.inputTopic, AuditEvents: "devcontrol-audit",
		PaymentApplicationResults:                        "devcontrol-payment-application",
		InstallmentPaymentRequests:                       "devcontrol-installment-payment",
		InstallmentPaymentReconciliationRequests:         "devcontrol-installment-reconcile-request",
		InstallmentPaymentReconciliationResults:          "devcontrol-installment-reconcile-result",
		InstallmentPaymentReconciliationAcknowledgements: "devcontrol-installment-reconcile-ack",
		NotificationCommands:                             "devcontrol-notification",
		NotificationSMSRequests:                          "devcontrol-notification-sms",
	}
	bus.Kafka.Consumer = config.Consumer{
		Topics:              []string{broker.inputTopic, bus.Kafka.Topics.InstallmentPaymentReconciliationResults},
		QuarantineTopic:     broker.quarantineTopic,
		InitialOffset:       "oldest",
		RetryInitialBackoff: 10 * time.Millisecond,
		RetryMaxBackoff:     time.Second,
	}
}

type developmentControlHTTPFixture struct {
	owner    *testing.T
	client   *http.Client
	baseURL  string
	token    string
	template string
}

func startDevelopmentControlHTTP(
	t *testing.T,
	merchant fakePartnerMerchantFixture,
	listener net.Listener,
) developmentControlHTTPFixture {
	t.Helper()

	settings, err := merchant.app.Config.DevelopmentControlSettings()
	require.NoError(t, err)
	require.True(t, settings.Enabled)
	address := listener.Addr().String()
	require.Equal(t, settings.ListenAddress, address)
	token := settings.Token.Reveal()
	template := merchant.app.Config.Usecases.CheckoutSession.EffectiveOTPTemplateID()
	notifications, ok := merchant.app.External.NotificationSubmitter.(*notificationfake.Client)
	require.True(t, ok)
	payments, ok := merchant.app.External.CheckoutPaymentClient.(*financialcorefake.Client)
	require.True(t, ok)
	handler, err := devcontrol.New(devcontrol.Config{
		Address:       address,
		Token:         model.NewSecret(token),
		OTPTemplateID: template,
		PaymentTopic:  merchant.app.Config.PaymentResultsTopic(),
	}, notifications, payments, merchant.app.Infrastructure.Publisher)
	require.NoError(t, err)

	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 4096,
	}
	serveResult := make(chan error, 1)
	go func() { serveResult <- server.Serve(listener) }()
	t.Cleanup(func() {
		require.NoError(t, server.Close())
		require.ErrorIs(t, <-serveResult, http.ErrServerClosed)
	})

	return developmentControlHTTPFixture{
		owner: t, client: &http.Client{Timeout: 20 * time.Second},
		baseURL: "http://" + address, token: token, template: template,
	}
}

type developmentControlHTTPCall struct {
	method string
	path   string
	body   string
	token  string
	origin string
	status int
}

func (c developmentControlHTTPFixture) request(t *testing.T, call developmentControlHTTPCall) []byte {
	t.Helper()

	req, err := http.NewRequestWithContext(
		t.Context(),
		call.method,
		c.baseURL+call.path,
		strings.NewReader(call.body),
	)
	require.NoError(t, err)
	if call.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	if call.token != "" {
		req.Header.Set("Authorization", "Bearer "+call.token)
	}

	if call.origin != "" {
		req.Header.Set("Origin", call.origin)
	}

	result, err := c.client.Do(req)
	require.NoError(t, err)
	defer func() { require.NoError(t, result.Body.Close()) }()
	require.Equal(t, call.status, result.StatusCode)
	require.Equal(t, "no-store", result.Header.Get("Cache-Control"))
	body, err := io.ReadAll(io.LimitReader(result.Body, 65536))
	require.NoError(t, err)

	return body
}

func (c developmentControlHTTPFixture) assertStatus(
	t *testing.T,
	path string,
	status checkoutpayment.PaymentStatus,
) {
	t.Helper()

	body := c.request(t, developmentControlHTTPCall{
		method: http.MethodGet, path: path, token: c.token, status: http.StatusOK,
	})
	var session financialcorefake.CheckoutSessionView
	require.NoError(t, json.Unmarshal(body, &session))
	require.Equal(t, status, session.Status)
	require.Positive(t, session.AmountMinor)
	require.Equal(t, string(model.IRRCurrency), session.Currency)
	require.False(t, session.ExpiresAt.IsZero())
}

func (c developmentControlHTTPFixture) paymentOutcome(t *testing.T, path, outcome string, status int) {
	t.Helper()

	body := c.request(t, developmentControlHTTPCall{
		method: http.MethodPost, path: path, token: c.token,
		body: fmt.Sprintf(`{"outcome":%q}`, outcome), status: status,
	})
	if status == http.StatusAccepted {
		var result struct {
			Published bool `json:"published"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		require.True(t, result.Published)
	}
}

// Keep each provider outcome independent of the other's checkout lifetime.
func prepareDevelopmentControlCustomer(
	t *testing.T,
	merchant fakePartnerMerchantFixture,
	mobile, nationalCode string,
) {
	t.Helper()

	admin := localFakeProviderActor()
	actor := localFakeProviderActor()
	fixtureID := map[string]string{
		"+989120000001": "8b000001-0000-4000-8000-000000000001",
		"+989120000002": "8b000001-0000-4000-8000-000000000002",
		"+989120000003": "8b000001-0000-4000-8000-000000000003",
		"+989120000004": "8b000001-0000-4000-8000-000000000004",
	}[mobile]
	require.NotEmpty(t, fixtureID)
	actor.SubjectID = model.SubjectID(uuid.MustParse(fixtureID))
	assignment := customercredituc.AssignInitialLimitInput{
		SubjectID: actor.SubjectID, CreditKind: model.PayInInstallmentsCreditKind,
	}
	initial, err := merchant.app.UseCases.CustomerCredit.AssignInitialLimit(merchant.ctx, assignment)
	require.NoError(t, err)
	require.Nil(t, initial.CreditLimit)

	var owner model.CreditOwnerID
	err = merchant.db.QueryRow(merchant.ctx, `
		SELECT credit_owner_id FROM bnpl.customer_profiles WHERE external_subject_id = $1
	`, actor.SubjectID.AsExternalSubjectID()).Scan(&owner)
	require.NoError(t, err)

	makeFakeProviderPolicy(
		t,
		merchant.app,
		admin,
		localFakeProviderActor(),
		initialcreditlimit.FamilyCode,
		"credit_owner",
		owner.String(),
		`{"default_amount_minor":90000000,"max_amount_minor":90000000,"valid_days":30}`,
	)
	credit := merchant.app.UseCases.CreditAllocation
	eligibilities, err := credit.PutEligibility(
		merchant.ctx,
		uuid.New(),
		creditallocationuc.EligibilityInput{NationalCode: nationalCode},
		admin.SubjectID.String(),
	)
	require.NoError(t, err)
	require.Len(t, eligibilities, 1)
	eligibilityID := eligibilities[0].ID
	_, err = credit.PutRule(merchant.ctx, creditallocationuc.RuleInput{
		Scope:            model.IndividualCreditAllocationScope,
		EligibilityID:    &eligibilityID,
		Currency:         model.IRRCurrency,
		CreditKind:       model.PayInInstallmentsCreditKind,
		Strategy:         model.FixedLimitCreditAllocationStrategy,
		FixedAmountMinor: 90_000_000,
	}, admin.SubjectID.String())
	require.NoError(t, err)

	assigned, err := merchant.app.UseCases.CustomerCredit.AssignInitialLimit(merchant.ctx, assignment)
	require.NoError(t, err)
	require.NotNil(t, assigned.CreditLimit)
}

type developmentControlPaymentFixture struct {
	fixture     fakeProviderCheckoutFixture
	before      checkoutRecoveryState
	controlPath string
	verify      fakePartnerRequest
}

func startDevelopmentControlPayment(
	t *testing.T,
	merchant fakePartnerMerchantFixture,
	business *httptest.Server,
	control developmentControlHTTPFixture,
	headers map[string]string,
	outcome string,
	mobile string,
) developmentControlPaymentFixture {
	t.Helper()

	order := "devcontrol-" + outcome
	body, err := json.Marshal(checkoutsessionrs.CreatePartnerRequestSchema{
		OutletID: merchant.onboarded.outlet, MerchantOrderID: order, IdempotencyKey: order,
		CustomerPhone: mobile, ReturnDestination: "synthetic-return",
		RequestedAmountMinor: 10_000_000, Currency: model.IRRCurrency,
	})
	require.NoError(t, err)
	response := callDevelopmentControlBusiness(t, business, fakePartnerRequest{
		method: http.MethodPost, path: "/api/v1/partner/checkout-sessions",
		headers: headers, body: string(body), status: http.StatusCreated,
	})
	var created checkoutsessionrs.PartnerCreateSuccessSchema
	require.NoError(t, json.Unmarshal(response, &created))
	hosted := fakePartnerHostedFixture{
		token:      created.Data.CheckoutSessionToken,
		path:       "/api/v1/checkout-sessions/" + created.Data.CheckoutSessionToken,
		generation: created.Data.EvaluationGeneration,
		orderID:    order, headers: headers,
	}
	response = callDevelopmentControlBusiness(t, business, fakePartnerRequest{
		method: http.MethodPut,
		path:   hosted.path + "/selection",
		body:   fmt.Sprintf(`{"credit_kind":"pay_in_installments","expected_evaluation_generation":%d}`, hosted.generation),
		status: http.StatusOK,
	})
	var selection struct {
		Data fakePartnerSelection `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response, &selection))
	selected := selection.Data
	require.NotNil(t, selected.Offer)
	require.Positive(t, selected.Generation)
	require.EqualValues(t, "approved", selected.Offer.Outcome)
	confirmation := confirmDevelopmentControlOTP(
		t,
		merchant,
		business,
		control,
		hosted,
		selected.Generation,
		mobile,
	)
	require.True(t, confirmation.PaymentRequired)
	require.False(t, confirmation.ReconfirmRequired)

	var payment fakeProviderCheckoutFixture
	payment.ctx, payment.db = merchant.ctx, merchant.db
	var providerSessionID string
	err = merchant.db.QueryRow(merchant.ctx, `
		SELECT s.contract_id, p.id, p.financial_payment_intent_id, p.financial_payment_session_id
		FROM bnpl.checkout_sessions s JOIN bnpl.payment_attempts p ON p.contract_id = s.contract_id
		WHERE s.public_token = $1 AND s.merchant_profile_id = $2
	`, hosted.token, merchant.onboarded.profile).Scan(
		&payment.contractID, &payment.attemptID, &payment.paymentIntentID, &providerSessionID,
	)
	require.NoError(t, err)
	redirect, err := url.Parse(confirmation.RedirectURL)
	require.NoError(t, err)
	require.Equal(t, control.baseURL, redirect.Scheme+"://"+redirect.Host)
	require.Equal(t, "/fake-payment/"+providerSessionID, redirect.EscapedPath())
	control.request(t, developmentControlHTTPCall{
		method: http.MethodGet, path: "/fake-payment/" + providerSessionID, status: http.StatusOK,
	})

	path := "/control/payments/" + providerSessionID
	control.request(t, developmentControlHTTPCall{
		method: http.MethodGet, path: path, status: http.StatusUnauthorized,
	})
	control.request(t, developmentControlHTTPCall{
		method: http.MethodGet, path: "/control/payments/not-a-session", token: control.token, status: http.StatusNotFound,
	})
	control.paymentOutcome(t, "/control/payments/"+uuid.NewString(), "success", http.StatusNotFound)
	control.assertStatus(t, path, checkoutpayment.RequiresActionPaymentStatus)
	before := readFakeCheckoutRecoveryState(t, payment)
	require.Equal(t, model.PaymentPendingContractStatus, before.contractStatus)
	require.Zero(t, before.paidAmount)
	require.Zero(t, before.increaseCount)
	require.Zero(t, before.activationCount)
	verify := fakePartnerRequest{
		method: http.MethodPost, path: "/api/v1/partner/checkout-sessions/" + hosted.token + "/verify",
		headers: headers, body: fmt.Sprintf(`{"merchant_order_id":%q}`, order), status: http.StatusConflict,
	}
	callDevelopmentControlBusiness(t, business, verify)

	return developmentControlPaymentFixture{
		fixture: payment, before: before, controlPath: path, verify: verify,
	}
}

func confirmDevelopmentControlOTP(
	t *testing.T,
	merchant fakePartnerMerchantFixture,
	business *httptest.Server,
	control developmentControlHTTPFixture,
	hosted fakePartnerHostedFixture,
	generation int,
	mobile string,
) checkoutsessionrs.HostedExternalConfirmResponseSchema {
	t.Helper()

	issued := callDevelopmentControlBusiness(t, business, fakePartnerRequest{
		method: http.MethodPost, path: hosted.path + "/otp-challenges",
		body: fmt.Sprintf(`{"expected_evaluation_generation":%d}`, generation), status: http.StatusOK,
	})
	var sent checkoutsessionrs.HostedExternalOTPSuccessSchema
	require.NoError(t, json.Unmarshal(issued, &sent))
	require.True(t, sent.Data.OTPSent)

	lookup := developmentControlHTTPCall{
		method: http.MethodPost, path: "/control/otp",
		body:  fmt.Sprintf(`{"recipient":%q,"template_id":%q}`, mobile, control.template),
		token: "invalid-token", status: http.StatusUnauthorized,
	}
	control.request(t, lookup)
	lookup.token, lookup.status = "", http.StatusUnauthorized
	control.request(t, lookup)
	lookup.token, lookup.origin, lookup.status = control.token, "http://example.invalid", http.StatusForbidden
	control.request(t, lookup)
	lookup.origin, lookup.status = control.baseURL, http.StatusOK
	data := control.request(t, lookup)
	var otp struct {
		Code string `json:"otp"`
	}
	require.NoError(t, json.Unmarshal(data, &otp))
	require.True(t, len(otp.Code) == 6, "one-time code is available only through the authorized listener")
	lookup.status = http.StatusNotFound
	control.request(t, lookup)

	wrongDigit := byte('0')
	if otp.Code[0] == wrongDigit {
		wrongDigit = '1'
	}

	wrong := string(wrongDigit) + otp.Code[1:]
	callDevelopmentControlBusiness(t, business, fakePartnerRequest{
		method: http.MethodPost, path: hosted.path + "/confirm", status: http.StatusBadRequest,
		headers: map[string]string{"Idempotency-Key": "wrong-otp-command"},
		body:    fmt.Sprintf(`{"expected_evaluation_generation":%d,"otp_code":%q}`, generation, wrong),
	})
	var contractCreated bool
	err := merchant.db.QueryRow(merchant.ctx, `
		SELECT contract_id IS NOT NULL FROM bnpl.checkout_sessions WHERE public_token = $1
	`, hosted.token).Scan(&contractCreated)
	require.NoError(t, err)
	require.False(t, contractCreated)

	confirmed := callDevelopmentControlBusiness(t, business, fakePartnerRequest{
		method: http.MethodPost, path: hosted.path + "/confirm", status: http.StatusOK,
		headers: map[string]string{"Idempotency-Key": "valid-otp-command"},
		body:    fmt.Sprintf(`{"expected_evaluation_generation":%d,"otp_code":%q}`, generation, otp.Code),
	})
	var result checkoutsessionrs.HostedExternalConfirmSuccessSchema
	require.NoError(t, json.Unmarshal(confirmed, &result))

	return result.Data
}

func callDevelopmentControlBusiness(
	t *testing.T,
	server *httptest.Server,
	call fakePartnerRequest,
) []byte {
	t.Helper()

	req, err := http.NewRequestWithContext(
		t.Context(),
		call.method,
		server.URL+call.path,
		strings.NewReader(call.body),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	for key, value := range call.headers {
		req.Header.Set(key, value)
	}

	result, err := server.Client().Do(req)
	require.NoError(t, err)
	defer func() { require.NoError(t, result.Body.Close()) }()
	require.Equal(t, call.status, result.StatusCode)
	body, err := io.ReadAll(io.LimitReader(result.Body, 65536))
	require.NoError(t, err)

	return body
}

func awaitDevelopmentControlDelivery(t *testing.T, deliveries <-chan earlyPaymentDelivery) earlyPaymentDelivery {
	t.Helper()

	delivery := awaitEarlyPaymentDelivery(t, deliveries)
	require.NoError(t, delivery.err)

	return delivery
}
