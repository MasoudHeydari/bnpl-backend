//go:build e2e && development

package e2e_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	notificationfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/notification/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	tracenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	resti18n "github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n/builtin"
)

func TestE2E_FakeProviderHostedCheckoutOTP(t *testing.T) {
	resetDatabase(t)

	const templateID = "synthetic-hosted-checkout-otp"
	t.Setenv("CHECKOUT_SESSION_OTP_TEMPLATE_ID", templateID)

	// Build the actual fake through the configuration factory, then bind it to
	// the existing checkout harness and PostgreSQL challenge store.
	clk := &adapterclock.Fixed{Location: time.UTC}
	fixtures, err := filepath.Abs("../../configs/fakes/notification.yaml")
	require.NoError(t, err)
	cfg := config.Config{
		Runtime: config.Runtime{Environment: "test"},
		External: config.External{
			Notification: config.ExternalNotification{
				Provider: "fake",
				Fake:     config.ExternalFake{FixturesFile: fixtures},
			},
		},
	}
	submitter, closer, err := cfg.NewExternalNotificationClient(nil, nil, clk)
	require.NoError(t, err)
	require.NotNil(t, closer)
	t.Cleanup(func() { require.NoError(t, closer.Close()) })

	fakeClient, ok := submitter.(*notificationfake.Client)
	require.True(t, ok)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{
		externalCustomerID:    externalCustomerID,
		notificationSubmitter: submitter,
	})
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)
	clk.Time = h.clock.Now()

	language, err := builtin.New(resti18n.LocaleENUS)
	require.NoError(t, err)

	engine := gin.New()
	engine.Use(middleware.TraceID(tracenoop.New()), middleware.Language(language, resti18n.LocaleENUS))
	checkoutsessionrs.RegisterCustomerToken(
		engine.Group("/api/v1"),
		h.CheckoutSession,
		checkoutsessionrs.RegisterOptions{},
	)
	path := "/api/v1/checkout-sessions/" + seed.Session.PublicToken.String()

	type request struct {
		EvaluationGeneration int    `json:"expected_evaluation_generation"`
		OTP                  string `json:"otp_code,omitempty"`
	}

	payload := request{EvaluationGeneration: seed.Session.EvaluationGeneration}
	response := postHostedFakeOTP(t, engine, path+"/otp-challenges", payload)
	require.Equal(t, http.StatusOK, response.Code)
	var issuance struct {
		Data struct {
			Sent bool `json:"otp_sent"`
		} `json:"data"`
	}
	err = json.Unmarshal(response.Body.Bytes(), &issuance)
	require.NoError(t, err)
	require.True(t, issuance.Data.Sent)

	challenge := h.queryOTPChallenge(seed.Session.ID)
	require.NotNil(t, challenge.NotificationAcceptedAt)
	require.NotNil(t, challenge.NotificationRequestID)
	require.NotNil(t, challenge.ExpiresAt)
	delivery, ok := fakeClient.Take(*challenge.NotificationRequestID)
	require.True(t, ok)
	require.Equal(t, templateID, delivery.TemplateID)
	require.Equal(t, "+989121111111", delivery.Recipient)
	require.True(t, challenge.ExpiresAt.Equal(delivery.ExpiresAt))
	code := delivery.Variables["code"]
	require.True(t, len(code) == 6, "notification must contain a six-digit OTP")
	_, ok = fakeClient.Take(*challenge.NotificationRequestID)
	require.False(t, ok, "test observation cannot read the same message twice")

	// Alter just one digit, ensuring the negative case differs from the
	// generated OTP without assuming a fixed code or exposing either value.
	wrongDigit := byte('0')
	if code[0] == wrongDigit {
		wrongDigit = '1'
	}

	payload.OTP = string(wrongDigit) + code[1:]
	response = postHostedFakeOTP(t, engine, path+"/confirm", payload, "wrong-otp-command")
	require.Equal(t, http.StatusBadRequest, response.Code)
	afterWrong := h.queryOTPChallenge(seed.Session.ID)
	require.Equal(t, 1, afterWrong.AttemptCount)
	require.Nil(t, afterWrong.VerifiedAt)
	require.Nil(t, h.querySession(seed.Session.ID).ContractID)
	require.Zero(t, h.fc.committedPaymentCount())

	payload.OTP = code
	response = postHostedFakeOTP(t, engine, path+"/confirm", payload, "valid-otp-command")
	require.Equal(t, http.StatusOK, response.Code)
	consumed := h.queryOTPChallenge(seed.Session.ID)
	require.NotNil(t, consumed.VerifiedAt)
	require.Nil(t, consumed.Verifier)
	row := h.querySession(seed.Session.ID)
	require.NotNil(t, row.ContractID)
	require.Equal(t, 1, h.fc.committedPaymentCount())

	response = postHostedFakeOTP(t, engine, path+"/confirm", payload, "valid-otp-command")
	require.Equal(t, http.StatusConflict, response.Code)
	require.Equal(t, 1, h.countCheckoutPaymentAttempts(*row.ContractID))
}

func postHostedFakeOTP(t *testing.T, engine *gin.Engine, path string, input any, keys ...string) *httptest.ResponseRecorder {
	t.Helper()

	body, err := json.Marshal(input)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if len(keys) > 0 {
		req.Header.Set("Idempotency-Key", keys[0])
	}
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, req)

	return response
}
