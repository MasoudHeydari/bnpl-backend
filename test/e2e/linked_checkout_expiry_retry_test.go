//go:build e2e

package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	tracenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

func TestE2E_LinkedCheckoutExpiryRetryAndCancel(t *testing.T) {
	for _, action := range []string{"retry", "cancel", "credit_reduced", "deadline"} {
		t.Run(action, func(t *testing.T) {
			resetDatabase(t)
			t.Setenv("CHECKOUT_SESSION_TTL", "1m")
			externalCustomerID := newExternalCustomer(t)
			recorder := &recordingNotificationSubmitter{}
			h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID, notificationSubmitter: recorder})
			seed := seedInitialPaymentCheckout(t, h, externalCustomerID)
			otpInput := checkoutsessionuc.RequestExternalOTPInput{Token: seed.Session.PublicToken, EvaluationGeneration: seed.Session.EvaluationGeneration}
			firstOTP, err := h.CheckoutSession.RequestExternalOTP(h.ctx, otpInput)
			require.NoError(t, err)
			first, err := h.CheckoutSession.ConfirmExternal(h.ctx, checkoutsessionuc.ConfirmExternalInput{Token: otpInput.Token, EvaluationGeneration: otpInput.EvaluationGeneration, OTP: recorder.lastCode(t)})
			require.NoError(t, err)
			contract := h.queryContractBySession(first.Session)
			attempt := h.queryCheckoutPaymentAttempt(contract.ID)
			h.processPaymentResult(h.buildCheckoutPaymentFailureProcessInput(attempt, contract, "terminal-"+action))
			terminal := h.queryCheckoutPaymentAttempt(contract.ID)
			require.Equal(t, model.FailedPaymentAttemptState, terminal.State)
			require.True(t, terminal.FinancialOutcomeResolved)
			h.clock.Time = seed.Session.ExpiresAt.Add(time.Second)
			if firstOTP.OTPNextIssueAt.After(h.clock.Time) {
				h.clock.Time = firstOTP.OTPNextIssueAt.UTC()
			}
			require.True(t, h.clock.Time.Before(contract.EffectivePaymentDeadline()))
			beforeCalls := h.fc.totalCallCount()
			partner, err := h.CheckoutSession.GetPartnerStatus(h.ctx, checkoutsessionuc.GetPartnerStatusInput{CheckoutSessionToken: otpInput.Token, ExternalMerchantID: seed.ExternalMerchantID, MerchantOutletID: seed.Session.MerchantOutletID})
			require.NoError(t, err)
			require.Equal(t, model.OpenCheckoutSessionStatus, partner.Status)
			engine := gin.New()
			engine.Use(middleware.TraceID(tracenoop.New()))
			engine.Use(func(c *gin.Context) {
				c.Next()
				if c.Writer.Status() >= http.StatusInternalServerError {
					t.Logf("checkout test internal error: %v", c.Errors)
				}
			})
			checkoutsessionrs.RegisterCustomerToken(engine.Group("/api/v1"), h.CheckoutSession, checkoutsessionrs.RegisterOptions{})
			path := "/api/v1/checkout-sessions/" + otpInput.Token.String()
			buyer := linkedCheckoutHTTP(t, engine, http.MethodGet, path, "", http.StatusOK)
			require.Equal(t, string(partner.Status), buyer["status"])
			poll := linkedCheckoutHTTP(t, engine, http.MethodGet, path+"/confirmation-status", "", http.StatusOK)
			require.Equal(t, string(partner.Status), poll["status"])
			require.Equal(t, checkoutsessionuc.ConfirmationNextActionRetryPayment, poll["next_action"])
			require.Equal(t, beforeCalls, h.fc.totalCallCount())
			if action == "cancel" {
				linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/cancel", "", http.StatusOK)
				stored := h.querySession(seed.Session.ID)
				require.Equal(t, model.CanceledCheckoutSessionStatus, stored.Status)
				require.Equal(t, model.CanceledContractStatus, h.queryContractBySession(stored).Status)
				require.Equal(t, 1, h.countCheckoutPaymentAttempts(contract.ID))
				require.Equal(t, beforeCalls, h.fc.totalCallCount())
				return
			}
			body := fmt.Sprintf(`{"evaluation_generation":%d}`, otpInput.EvaluationGeneration)
			linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", body, http.StatusUnprocessableEntity)
			if action == "deadline" {
				h.clock.Time = contract.EffectivePaymentDeadline()
				status := linkedCheckoutHTTP(t, engine, http.MethodGet, path+"/confirmation-status", "", http.StatusOK)
				require.NotEqual(t, checkoutsessionuc.ConfirmationNextActionRetryPayment, status["next_action"])
				linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/otp", body, http.StatusConflict)
				require.Equal(t, 1, h.countCheckoutPaymentAttempts(contract.ID))
				require.Equal(t, beforeCalls, h.fc.totalCallCount())
				return
			}

			secondOTP := linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/otp", body, http.StatusOK)
			require.Equal(t, true, secondOTP["otp_sent"])
			confirmBody := fmt.Sprintf(`{"evaluation_generation":%d,"otp":%q}`, otpInput.EvaluationGeneration, recorder.lastCode(t))
			if action == "credit_reduced" {
				updateCreditAccountLimit(t, seed.CustomerID, 1)
				linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", confirmBody, http.StatusConflict)
				require.Equal(t, 1, h.countCheckoutPaymentAttempts(contract.ID))
				require.Equal(t, beforeCalls, h.fc.totalCallCount())
				return
			}

			retry := linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", confirmBody, http.StatusOK)
			require.NotEmpty(t, retry["redirect_url"])
			stored := h.querySession(seed.Session.ID)
			require.Equal(t, contract.ID, *stored.ContractID)
			require.Equal(t, *first.Session.DecisionID, *stored.DecisionID)
			require.Equal(t, 2, h.countCheckoutPaymentAttempts(contract.ID))
			require.Equal(t, 2, h.fc.committedPaymentCount())
			require.Equal(t, model.ProcessingCheckoutSessionStatus, stored.Status)
			updatedContract := h.queryContractBySession(stored)
			replacement := h.queryCheckoutPaymentAttempt(updatedContract.ID)
			require.NotEqual(t, attempt.ID, replacement.ID)
			require.NotEqual(t, attempt.IdempotencyKey, replacement.IdempotencyKey)
			h.processPaymentResult(h.buildCheckoutPaymentProcessInput(replacement, updatedContract, "retry-payment-succeeded"))
			completed := h.querySession(seed.Session.ID)
			require.Equal(t, model.VerifyPendingCheckoutSessionStatus, completed.Status)
			require.Equal(t, model.ActiveContractStatus, h.queryContractBySession(completed).Status)
		})
	}
}

func linkedCheckoutHTTP(t *testing.T, engine *gin.Engine, method, path, body string, want int) map[string]any {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, want, rec.Code, rec.Body.String())
	if want >= 400 {
		return nil
	}

	var envelope struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
	return envelope.Data
}
