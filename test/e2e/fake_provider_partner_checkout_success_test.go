//go:build e2e && development

package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	notificationfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/notification/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/event/checkoutlifecycle"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

func TestE2E_FakeProviderPartnerCheckoutFromUnseededMerchantToVerifiedPurchase(t *testing.T) {
	merchant := prepareFakePartnerMerchant(t)
	approveFakePartnerCommercialTerms(t, merchant)
	hosted := startFakePartnerCheckout(t, merchant, "synthetic-partner-approved-terms")
	selected := selectFakePartnerCredit(t, merchant.engine, hosted)
	require.EqualValues(t, "approved", selected.Offer.Outcome)
	verifyFakePartnerPurchaseAfterSelection(t, merchant, hosted, selected.Generation)
}

func verifyFakePartnerPurchaseAfterSelection(
	t *testing.T,
	merchant fakePartnerMerchantFixture,
	hosted fakePartnerHostedFixture,
	generation int,
) {
	t.Helper()

	confirmation := confirmFakePartnerHostedOTP(t, merchant, hosted, generation)
	require.True(t, confirmation.PaymentRequired)
	require.NotEmpty(t, confirmation.RedirectURL)

	var payment fakeProviderCheckoutFixture
	payment.ctx, payment.db = merchant.ctx, merchant.db
	var providerSessionID string
	err := merchant.db.QueryRow(
		merchant.ctx,
		`
		SELECT s.contract_id, p.id, p.financial_payment_intent_id, p.financial_payment_session_id
		FROM bnpl.checkout_sessions s
		JOIN bnpl.payment_attempts p ON p.contract_id = s.contract_id
		WHERE s.public_token = $1 AND s.customer_id = $2 AND s.merchant_profile_id = $3
		`,
		hosted.token,
		merchant.customer.id,
		merchant.onboarded.profile,
	).Scan(&payment.contractID, &payment.attemptID, &payment.paymentIntentID, &providerSessionID)
	require.NoError(t, err)
	require.NotEmpty(t, providerSessionID)
	redirect, err := url.Parse(confirmation.RedirectURL)
	require.NoError(t, err)
	base, err := url.Parse(merchant.app.Config.External.FinancialCore.Fake.PaymentBaseURL)
	require.NoError(t, err)
	require.Equal(t, base.Host, redirect.Host)
	require.Equal(t, strings.TrimSuffix(base.Path, "/")+"/"+providerSessionID, redirect.Path)

	before := readFakeCheckoutRecoveryState(t, payment)
	require.Equal(t, model.PaymentPendingContractStatus, before.contractStatus)
	require.Zero(t, before.paidAmount)
	require.Zero(t, before.increaseCount)
	require.Zero(t, before.activationCount)
	require.Zero(t, before.recoveryInboxCount)

	// A Merchant verification attempt does not substitute for authoritative
	// provider payment evidence, even after BNPL generated the redirect.
	verify := fakePartnerRequest{
		method:  http.MethodPost,
		path:    "/api/v1/partner/checkout-sessions/" + hosted.token + "/verify",
		headers: hosted.headers,
		body:    fmt.Sprintf(`{"merchant_order_id":%q}`, hosted.orderID),
		status:  http.StatusConflict,
	}
	callFakePartnerCheckout(t, merchant.engine, verify)
	require.Equal(t, before, readFakeCheckoutRecoveryState(t, payment))

	broker := startEarlyPaymentBroker(t)
	merchant.app.Config.Infrastructure.Messaging.Kafka.Topics.PaymentResults = broker.inputTopic
	registry, err := merchant.app.RegisterConsumers()
	require.NoError(t, err)
	deliveries, stop := broker.subscribe(t, registry.Handle)
	fc, ok := merchant.app.External.CheckoutPaymentClient.(*financialcorefake.Client)
	require.True(t, ok)

	complete := func() earlyPaymentDelivery {
		require.NoError(t, fc.CompleteCheckoutSimulation(
			merchant.ctx,
			broker.producer,
			merchant.app.Config.PaymentResultsTopic(),
			providerSessionID,
			checkoutpayment.SucceededPaymentStatus,
		))
		delivery := awaitEarlyPaymentDelivery(t, deliveries)
		require.NoError(t, delivery.err)

		return delivery
	}
	first := complete()
	paid := readFakeCheckoutRecoveryState(t, payment)
	require.Equal(t, model.ActiveContractStatus, paid.contractStatus)
	require.Equal(t, model.SucceededPaymentAttemptState, paid.attemptState)
	require.Equal(t, model.PaidInstallmentStatus, paid.installmentStatus)
	require.Positive(t, paid.paidAmount)
	require.False(t, paid.paidAt.IsZero())
	require.Positive(t, paid.exposure)
	require.Equal(t, paid.exposure, paid.amountIncreased)
	require.Equal(t, 1, paid.increaseCount)
	require.Equal(t, 1, paid.activationCount)
	require.Zero(t, paid.recoveryInboxCount, "this test must use the authoritative Kafka lane")

	var status model.CheckoutSessionStatus
	err = merchant.db.QueryRow(
		merchant.ctx, "SELECT status FROM bnpl.checkout_sessions WHERE public_token = $1", hosted.token,
	).Scan(&status)
	require.NoError(t, err)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, status)

	replayed := complete()
	require.Equal(t, first.message.Value, replayed.message.Value)
	require.Equal(t, paid, readFakeCheckoutRecoveryState(t, payment))
	require.Eventually(t, func() bool {
		return broker.committedOffset(t) == replayed.message.Offset+1
	}, 15*time.Second, 100*time.Millisecond)
	stop()

	var inboxCount int
	err = merchant.db.QueryRow(merchant.ctx, `
		SELECT count(*) FROM bnpl.integration_inbox
		WHERE external_reference = $1 AND source_service = 'financial-core' AND status = 'processed'
	`, payment.paymentIntentID).Scan(&inboxCount)
	require.NoError(t, err)
	require.Equal(t, 1, inboxCount)

	verify.status = http.StatusOK
	verified := callFakePartnerCheckout(t, merchant.engine, verify)
	var firstVerification checkoutsessionrs.VerifyByMerchantSuccessSchema
	require.NoError(t, json.Unmarshal(verified.Body.Bytes(), &firstVerification))
	require.Equal(t, model.CompletedCheckoutSessionStatus, firstVerification.Data.Status)
	require.Equal(t, hosted.orderID, firstVerification.Data.MerchantOrderID)
	require.False(t, firstVerification.Data.VerifiedAt.IsZero())
	repeat := callFakePartnerCheckout(t, merchant.engine, verify)
	var replayVerification checkoutsessionrs.VerifyByMerchantSuccessSchema
	require.NoError(t, json.Unmarshal(repeat.Body.Bytes(), &replayVerification))
	require.Equal(t, firstVerification.Data, replayVerification.Data)
	require.Equal(t, paid, readFakeCheckoutRecoveryState(t, payment))

	var completionCount int
	var verifiedByOriginal bool
	err = merchant.db.QueryRow(
		merchant.ctx,
		`
		SELECT s.merchant_verified_terminal_id = s.merchant_terminal_id,
			(SELECT count(*) FROM bnpl.integration_outbox
			  WHERE event_type = $2 AND payload #>> '{data,checkout_session_id}' = s.public_token
			    AND payload #>> '{data,completion_method}' = 'merchant_verified')
		FROM bnpl.checkout_sessions s WHERE s.public_token = $1 AND s.merchant_verified_at IS NOT NULL
		`,
		hosted.token,
		checkoutlifecycle.EventTypeCompleted,
	).Scan(&verifiedByOriginal, &completionCount)
	require.NoError(t, err)
	require.True(t, verifiedByOriginal)
	require.Equal(t, 1, completionCount)
}

func approveFakePartnerCommercialTerms(t *testing.T, merchant fakePartnerMerchantFixture) {
	t.Helper()

	approveFakeCommercialTermsForChannel(t, merchant, model.OnlinePurchaseChannel)
}

func approveFakeCommercialTermsForChannel(t *testing.T, merchant fakePartnerMerchantFixture, channel model.PurchaseChannel) {
	t.Helper()

	const proposePermission = "bnpl:merchantcommercialterms:propose:any"
	const reviewPermission = "bnpl:merchantcommercialterms:review:any"
	const maximum = 70_000_000
	// The same operator has both permissions so the negative self-review
	// exercise independently tests maker/checker separation, not a missing grant.
	maker, checker := localFakeProviderActor(), localFakeProviderActor()
	require.NotEqual(t, maker.SubjectID, checker.SubjectID)
	makerHeaders := authHeaders(maker.SubjectID, proposePermission, reviewPermission)
	checkerHeaders := authHeaders(checker.SubjectID, reviewPermission)
	for _, headers := range []map[string]string{makerHeaders, checkerHeaders} {
		headers[header.AuthTenantID] = maker.TenantID.String()
		headers[header.AuthContextID] = maker.ContextID.String()
	}

	path := "/api/v1/admin/merchants/" + merchant.onboarded.profile.String() + "/commercial-terms/proposals"
	proposalBody := fmt.Sprintf(
		`{
		"command_id":%q,"agreement_id":%q,"financing_plan_version_id":%q,"purchase_channel":%q,
		"terms":{"funding_models":["platform_funded"],"settlement_models":["direct"],"currencies":["IRR"],
		"risk_tier":"high","max_purchase_amount_minor":%d,"currency":"IRR","max_tenure_months":4},
		"reason":"Approve explicit synthetic pilot terms through the normal workflow"
		}`,
		uuid.NewString(),
		merchant.onboarded.agreement.String(),
		model.FinancingPlanVersionID(financingplanfixture.PayIn4UpfrontVersionID).String(),
		channel,
		maximum,
	)
	proposal := fakePartnerRequest{
		method: http.MethodPost, path: path, headers: makerHeaders, body: proposalBody, status: http.StatusCreated,
	}

	response := callFakePartnerCheckout(t, merchant.engine, proposal)
	pending := decodeFakePartnerCommercialTerms(t, response.Body.Bytes())
	require.Equal(t, "pending", pending.Status)
	require.False(t, pending.Replayed)
	require.NotEmpty(t, pending.ProposalID)
	require.Equal(t, merchant.onboarded.profile.String(), pending.MerchantProfileID)

	proposal.status = http.StatusOK
	response = callFakePartnerCheckout(t, merchant.engine, proposal)
	replayed := decodeFakePartnerCommercialTerms(t, response.Body.Bytes())
	require.True(t, replayed.Replayed)
	require.Equal(t, pending.ProposalID, replayed.ProposalID)
	require.Equal(t, pending.DecisionID, replayed.DecisionID)

	review := fakePartnerRequest{
		method:  http.MethodPost,
		path:    path + "/" + pending.ProposalID + "/review",
		headers: makerHeaders,
		body:    fmt.Sprintf(`{"command_id":%q,"approve":true,"reason":"Independent validation of signed authorized terms"}`, uuid.NewString()),
		status:  http.StatusForbidden,
	}
	callFakePartnerCheckout(t, merchant.engine, review)

	var supported bool
	err := merchant.db.QueryRow(merchant.ctx, `
		SELECT currencies ? 'IRR' FROM bnpl.merchant_profiles WHERE id = $1
	`, merchant.onboarded.profile).Scan(&supported)
	require.NoError(t, err)
	require.False(t, supported, "proposal and denied self-review must not authorize commercial terms")

	review.headers, review.status = checkerHeaders, http.StatusOK
	response = callFakePartnerCheckout(t, merchant.engine, review)
	approved := decodeFakePartnerCommercialTerms(t, response.Body.Bytes())
	require.Equal(t, "approved", approved.Status)
	require.False(t, approved.Replayed)
	require.Equal(t, pending.ProposalID, approved.ProposalID)
	require.NotEqual(t, pending.DecisionID, approved.DecisionID)
	response = callFakePartnerCheckout(t, merchant.engine, review)
	replayed = decodeFakePartnerCommercialTerms(t, response.Body.Bytes())
	require.True(t, replayed.Replayed)
	require.Equal(t, approved.ProposalID, replayed.ProposalID)
	require.Equal(t, approved.DecisionID, replayed.DecisionID)

	const expectedJSON = `{
		"funding_models":["platform_funded"],"settlement_models":["direct"],"currencies":["IRR"],
		"risk_tier":"high","max_amount_minor":70000000,"currency":"IRR","max_tenure_months":4
	}`
	var persistedJSON []byte
	err = merchant.db.QueryRow(merchant.ctx, `
		SELECT jsonb_build_object(
			'funding_models', funding_models, 'settlement_models', settlement_models, 'currencies', currencies,
			'risk_tier', risk_tier, 'max_amount_minor', max_amount_minor, 'currency', currency,
			'max_tenure_months', max_tenure_months
		)
		FROM bnpl.merchant_profiles WHERE id = $1
	`, merchant.onboarded.profile).Scan(&persistedJSON)
	require.NoError(t, err)
	require.JSONEq(t, expectedJSON, string(persistedJSON))
}

type fakePartnerCommercialTermsResult struct {
	ProposalID        string `json:"proposal_id"`
	DecisionID        string `json:"decision_id"`
	MerchantProfileID string `json:"merchant_profile_id"`
	Status            string `json:"status"`
	Replayed          bool   `json:"replayed"`
}

func decodeFakePartnerCommercialTerms(t *testing.T, body []byte) fakePartnerCommercialTermsResult {
	t.Helper()

	var envelope struct {
		Data fakePartnerCommercialTermsResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &envelope))

	return envelope.Data
}

func confirmFakePartnerHostedOTP(
	t *testing.T,
	merchant fakePartnerMerchantFixture,
	hosted fakePartnerHostedFixture,
	generation int,
) checkoutsessionrs.HostedExternalConfirmResponseSchema {
	t.Helper()

	issued := callFakePartnerCheckout(t, merchant.engine, fakePartnerRequest{
		method: http.MethodPost, path: hosted.path + "/otp-challenges", status: http.StatusOK,
		body: fmt.Sprintf(`{"expected_evaluation_generation":%d}`, generation),
	})
	var sent checkoutsessionrs.HostedExternalOTPSuccessSchema
	require.NoError(t, json.Unmarshal(issued.Body.Bytes(), &sent))
	require.True(t, sent.Data.OTPSent)

	notification, ok := merchant.app.External.NotificationSubmitter.(*notificationfake.Client)
	require.True(t, ok)
	template := merchant.app.Config.Usecases.CheckoutSession.EffectiveOTPTemplateID()
	code, ok := notification.TakeOTP(fakeProviderCustomerMobile, template)
	require.True(t, ok && len(code) == 6, "read the one-time OTP from the exact recipient/template fixture")
	_, ok = notification.TakeOTP(fakeProviderCustomerMobile, template)
	require.False(t, ok, "the same delivery cannot be read twice")

	wrongDigit := byte('0')
	if code[0] == wrongDigit {
		wrongDigit = '1'
	}

	wrong := string(wrongDigit) + code[1:]
	callFakePartnerCheckout(t, merchant.engine, fakePartnerRequest{
		method: http.MethodPost, path: hosted.path + "/confirm", status: http.StatusBadRequest,
		headers: map[string]string{"Idempotency-Key": "wrong-otp-command"},
		body:    fmt.Sprintf(`{"expected_evaluation_generation":%d,"otp_code":%q}`, generation, wrong),
	})
	var contractCreated bool
	err := merchant.db.QueryRow(merchant.ctx, `
		SELECT contract_id IS NOT NULL FROM bnpl.checkout_sessions WHERE public_token = $1
	`, hosted.token).Scan(&contractCreated)
	require.NoError(t, err)
	require.False(t, contractCreated, "an incorrect OTP must not create a contract")

	confirmed := callFakePartnerCheckout(t, merchant.engine, fakePartnerRequest{
		method: http.MethodPost, path: hosted.path + "/confirm", status: http.StatusOK,
		headers: map[string]string{"Idempotency-Key": "valid-otp-command"},
		body:    fmt.Sprintf(`{"expected_evaluation_generation":%d,"otp_code":%q}`, generation, code),
	})
	var confirmation checkoutsessionrs.HostedExternalConfirmSuccessSchema
	require.NoError(t, json.Unmarshal(confirmed.Body.Bytes(), &confirmation))
	require.False(t, confirmation.Data.ReconfirmRequired)

	var verified int
	err = merchant.db.QueryRow(merchant.ctx, `
		SELECT count(*)
		FROM bnpl.otp_challenges ch
		JOIN bnpl.checkout_sessions s ON ch.subject_key = s.id::text
		WHERE s.public_token = $1 AND ch.purpose = 'hosted_checkout_confirm'
		  AND ch.verified_at IS NOT NULL AND ch.verifier IS NULL
	`, hosted.token).Scan(&verified)
	require.NoError(t, err)
	require.Equal(t, 1, verified)

	return confirmation.Data
}
