//go:build development

package devcontrol

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	notificationfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/notification/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/paymentresult"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/external/notification"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const (
	testAddress   = "127.0.0.1:19081"
	testTopic     = "local-test-config-payment-results"
	testTemplate  = "synthetic-checkout-otp"
	testRecipient = "+12025550109"
)

type testControl struct {
	handler       http.Handler
	clock         *adapterclock.Fixed
	notifications *notificationfake.Client
	payments      *financialcorefake.Client
	publisher     *capturePublisher
	token         string
}

type capturePublisher struct {
	mu   sync.Mutex
	sent []messaging.Message
	fail bool
}

func (p *capturePublisher) Publish(_ context.Context, topic string, message messaging.Message) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.fail {
		return errors.New("synthetic broker unavailable")
	}

	message.Topic = topic
	p.sent = append(p.sent, message)

	return nil
}

func (p *capturePublisher) Close() error { return nil }

func TestOnlyLocalAuthenticatedRequestsCanConsumeOTP(t *testing.T) {
	t.Parallel()

	h := newTestControl(t)
	h.submitOTP(t, "one")

	valid := fmt.Sprintf(`{"recipient":%q,"template_id":%q}`, testRecipient, testTemplate)
	for _, tc := range []struct {
		name   string
		status int
		alter  func(*http.Request)
	}{
		{"no token", http.StatusUnauthorized, func(r *http.Request) { r.Header.Del("Authorization") }},
		{"wrong token", http.StatusUnauthorized, func(r *http.Request) { r.Header.Set("Authorization", "Bearer wrong") }},
		{"rebinding Host", http.StatusForbidden, func(r *http.Request) { r.Host = "other.local:19081" }},
		{"nonloopback peer", http.StatusForbidden, func(r *http.Request) { r.RemoteAddr = "192.0.2.1:49321" }},
		{"other origin", http.StatusForbidden, func(r *http.Request) { r.Header.Set("Origin", "http://other.local") }},
		{"forwarded peer", http.StatusForbidden, func(r *http.Request) { r.Header.Set("X-Forwarded-For", "192.0.2.1") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := h.request(t, http.MethodPost, "/control/otp", valid)
			tc.alter(request)
			response := h.serve(request)
			require.Equal(t, tc.status, response.Code)
			require.Empty(t, response.Header().Get("Access-Control-Allow-Origin"))
			require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		})
	}

	wrong := fmt.Sprintf(`{"recipient":%q,"template_id":"other"}`, testRecipient)
	response := h.serve(h.request(t, http.MethodPost, "/control/otp", wrong))
	require.Equal(t, http.StatusBadRequest, response.Code)

	request := h.request(t, http.MethodPost, "/control/otp", valid)
	request.Header.Set("Origin", "http://"+testAddress)
	response = h.serve(request)
	require.Equal(t, http.StatusOK, response.Code)
	require.JSONEq(t, `{"otp":"490031"}`, response.Body.String())
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))

	response = h.serve(h.request(t, http.MethodPost, "/control/otp", valid))
	require.Equal(t, http.StatusNotFound, response.Code)
}

func TestOTPExpirationAndAmbiguityDoNotConsumeAnotherMessage(t *testing.T) {
	t.Parallel()

	h := newTestControl(t)
	first := h.submitOTP(t, "first")
	second := h.submitOTP(t, "second")
	body := fmt.Sprintf(`{"recipient":%q,"template_id":%q}`, testRecipient, testTemplate)
	response := h.serve(h.request(t, http.MethodPost, "/control/otp", body))
	require.Equal(t, http.StatusNotFound, response.Code)

	_, ok := h.notifications.Take(first)
	require.True(t, ok, "ambiguity must not consume first entry")
	_, ok = h.notifications.Take(second)
	require.True(t, ok, "ambiguity must not consume second entry")

	h.submitOTP(t, "expired")
	h.clock.Time = h.clock.Now().Add(time.Minute)
	response = h.serve(h.request(t, http.MethodPost, "/control/otp", body))
	require.Equal(t, http.StatusNotFound, response.Code)
}

func TestPaymentOnlyAcceptsSessionAndPublishesConfiguredResult(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		input string
		event string
		state checkoutpayment.PaymentStatus
	}{
		{"success", "succeeded", checkoutpayment.SucceededPaymentStatus},
		{"failure", "failed", checkoutpayment.FailedPaymentStatus},
		{"cancel", "canceled", checkoutpayment.CanceledPaymentStatus},
		{"expire", "failed", checkoutpayment.ExpiredPaymentStatus},
	} {
		t.Run(tc.input, func(t *testing.T) {
			t.Parallel()

			h := newTestControl(t)
			payment := h.createPayment(t)
			path := "/control/payments/" + payment.PaymentSessionID
			request := h.request(t, http.MethodGet, "/fake-payment/"+payment.PaymentSessionID, "")
			request.Header.Del("Authorization")
			page := h.serve(request)
			require.Equal(t, http.StatusOK, page.Code)
			require.Contains(t, page.Body.String(), "BNPL local payment simulator")
			require.NotContains(t, page.Body.String(), payment.PaymentIntentID)
			require.NotContains(t, page.Body.String(), h.token)

			request = h.request(t, http.MethodGet, path, "")
			request.Header.Del("Authorization")
			unauthenticated := h.serve(request)
			require.Equal(t, http.StatusUnauthorized, unauthenticated.Code)
			read := h.serve(h.request(t, http.MethodGet, path, ""))
			require.Equal(t, http.StatusOK, read.Code)
			require.Contains(t, read.Body.String(), "requires_action")

			body := fmt.Sprintf(`{"outcome":%q}`, tc.input)
			wrongPath := "/control/payments/" + payment.PaymentIntentID
			unknown := h.serve(h.request(t, http.MethodPost, wrongPath, body))
			require.Equal(t, http.StatusNotFound, unknown.Code)

			smuggled := fmt.Sprintf(`{"outcome":%q,"payment_intent_id":%q}`, tc.input, payment.PaymentIntentID)
			unknown = h.serve(h.request(t, http.MethodPost, path, smuggled))
			require.Equal(t, http.StatusBadRequest, unknown.Code)
			require.Empty(t, h.publisher.sent)

			original := h.serve(h.request(t, http.MethodPost, path, body))
			require.Equal(t, http.StatusAccepted, original.Code)
			require.Len(t, h.publisher.sent, 1)
			message := h.publisher.sent[0]
			require.Equal(t, testTopic, message.Topic)
			event, err := paymentresult.DecodePaymentResult(message.Value)
			require.NoError(t, err)
			require.Equal(t, "financial_core.payment_result.v1", event.EventType)
			require.Equal(t, tc.event, event.Status)
			require.Equal(t, payment.PaymentIntentID, event.PaymentIntentID)
			require.Equal(t, payment.PaymentSessionID, event.PaymentSessionID)
			require.Equal(t, payment.InvoiceID, event.InvoiceID)

			snapshot, err := h.payments.CheckoutSimulationSession(payment.PaymentSessionID)
			require.NoError(t, err)
			require.Equal(t, tc.state, snapshot.Status)

			repeat := h.serve(h.request(t, http.MethodPost, path, body))
			require.Equal(t, http.StatusAccepted, repeat.Code)
			require.Len(t, h.publisher.sent, 2)
			require.Equal(t, message, h.publisher.sent[1])

			conflict := "cancel"
			if conflict == tc.input {
				conflict = "failure"
			}

			response := h.serve(h.request(t, http.MethodPost, path, fmt.Sprintf(`{"outcome":%q}`, conflict)))
			require.Equal(t, http.StatusConflict, response.Code)
			require.Len(t, h.publisher.sent, 2)
		})
	}
}

func TestFailedPublicationCanRetryTheSameOutcome(t *testing.T) {
	t.Parallel()

	h := newTestControl(t)
	payment := h.createPayment(t)
	path := "/control/payments/" + payment.PaymentSessionID
	h.publisher.fail = true
	body := `{"outcome":"success"}`
	response := h.serve(h.request(t, http.MethodPost, path, body))
	require.Equal(t, http.StatusBadGateway, response.Code)
	require.Empty(t, h.publisher.sent)

	h.publisher.fail = false
	response = h.serve(h.request(t, http.MethodPost, path, body))
	require.Equal(t, http.StatusAccepted, response.Code)
	require.Len(t, h.publisher.sent, 1)
	event, err := paymentresult.DecodePaymentResult(h.publisher.sent[0].Value)
	require.NoError(t, err)
	require.EqualValues(t, payment.AmountMinor, event.PaidAmountMinor)
}

func newTestControl(t *testing.T) testControl {
	t.Helper()

	clk := &adapterclock.Fixed{
		Time:     time.Unix(1_800_000_000, 0).UTC(),
		Location: time.UTC,
	}
	notifications, err := notificationfake.New(clk, notificationfake.Accepted)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, notifications.Close()) })

	payments, err := financialcorefake.New(financialcorefake.Config{CheckoutOutcome: "pending"}, clk)
	require.NoError(t, err)

	var raw [32]byte
	_, err = rand.Read(raw[:])
	require.NoError(t, err)
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	publisher := &capturePublisher{}
	handler, err := New(
		Config{
			Address:       testAddress,
			Token:         model.NewSecret(token),
			OTPTemplateID: testTemplate,
			PaymentTopic:  testTopic,
		},
		notifications,
		payments,
		publisher,
	)
	require.NoError(t, err)

	return testControl{
		handler:       handler,
		clock:         clk,
		notifications: notifications,
		payments:      payments,
		publisher:     publisher,
		token:         token,
	}
}

func (h testControl) request(t *testing.T, method, path, body string) *http.Request {
	t.Helper()

	request := httptest.NewRequestWithContext(t.Context(), method, "http://"+testAddress+path, strings.NewReader(body))
	request.RemoteAddr = "127.0.0.1:39101"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+h.token)

	return request
}

func (h testControl) serve(request *http.Request) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)

	return response
}

func (h testControl) submitOTP(t *testing.T, key string) string {
	t.Helper()

	result, err := h.notifications.Submit(t.Context(), notification.SubmitInput{
		TemplateID:     testTemplate,
		Recipient:      testRecipient,
		Variables:      map[string]string{"code": "490031", "unrelated": "never return me"},
		IdempotencyKey: key,
		CorrelationID:  "synthetic-request",
		ExpiresAt:      h.clock.Now().Add(time.Minute),
	})
	require.NoError(t, err)

	return result.RequestID
}

func (h testControl) createPayment(t *testing.T) checkoutpayment.CreateCheckoutPaymentResult {
	t.Helper()

	version := int64(1)
	source := checkoutpayment.PrepareCollectionObligationInput{
		SourceType:         paymentresult.SourceTypeBNPLContract,
		SourceID:           uuid.NewString(),
		SourceVersion:      &version,
		ExternalMerchantID: uuid.NewString(),
		ExternalCustomerID: uuid.NewString(),
		Currency:           "IRR",
		AmountMinor:        700,
		Application:        checkoutpayment.PreRecognitionCashCollectionApplication,
		Description:        "Synthetic activation",
		DueAt:              h.clock.Now().Add(time.Minute),
	}
	obligation, err := h.payments.PrepareCollectionObligation(t.Context(), source)
	require.NoError(t, err)

	payment, err := h.payments.CreateCheckoutPayment(t.Context(), checkoutpayment.CreateCheckoutPaymentInput{
		IdempotencyKey:         "synthetic-test-" + uuid.NewString(),
		SourceType:             source.SourceType,
		SourceID:               source.SourceID,
		SourceVersion:          source.SourceVersion,
		PayerType:              checkoutpayment.PartyCustomer,
		PayerID:                source.ExternalCustomerID,
		PayeeType:              obligation.PaymentRecipientType,
		PayeeID:                obligation.PaymentRecipientID,
		AmountMinor:            source.AmountMinor,
		Currency:               source.Currency,
		CollectionObligationID: obligation.CollectionObligationID,
		SuccessReturnURL:       "http://localhost/success",
		FailureReturnURL:       "http://localhost/failure",
		CancelReturnURL:        "http://localhost/cancel",
		Description:            "Synthetic checkout",
		ExpiresAt:              source.DueAt,
	})
	require.NoError(t, err)

	return payment
}

type disconnectedWriter struct{ header http.Header }

func (w disconnectedWriter) Header() http.Header { return w.header }

func (disconnectedWriter) WriteHeader(_ int) {}

func (disconnectedWriter) Write(_ []byte) (int, error) { return 0, io.ErrClosedPipe }

func TestDisconnectAbortsResponseWithoutLoggingPayload(t *testing.T) {
	t.Parallel()

	writer := disconnectedWriter{header: make(http.Header)}
	require.PanicsWithValue(t, http.ErrAbortHandler, func() {
		writeText(writer, "text/plain", "synthetic browser response")
	})
	require.PanicsWithValue(t, http.ErrAbortHandler, func() {
		writeJSON(writer, http.StatusOK, map[string]string{"otp": "490031"})
	})
}
