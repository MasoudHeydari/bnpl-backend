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

	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

func TestE2E_LinkedCheckoutExpiryRetryAndCancel(t *testing.T) {
	for _, action := range []string{"retry", "delayed_retry", "provider_canceled", "cancel", "credit_reduced", "credit_revoked", "deadline"} {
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
			first, err := h.CheckoutSession.ConfirmExternal(h.ctx, checkoutsessionuc.ConfirmExternalInput{Token: otpInput.Token, EvaluationGeneration: otpInput.EvaluationGeneration, OTP: recorder.lastCode(t), IdempotencyKey: "initial-confirm"})
			require.NoError(t, err)
			contract := h.queryContractBySession(first.Session)
			attempt := h.queryCheckoutPaymentAttempt(contract.ID)
			terminalInput := h.buildCheckoutPaymentFailureProcessInput(attempt, contract, "terminal-"+action)
			expectedState := model.FailedPaymentAttemptState
			if action == "provider_canceled" {
				// This is an authoritative canceled payment, not a local
				// checkout cancellation. Override only the isolated Fake FC.
				h.fc.mu.Lock()
				h.fc.authoritativeStatus[*attempt.FinancialPaymentIntentID] = paymentAuthoritativeStatus{
					status: extcheckoutpayment.CanceledPaymentStatus,
				}
				h.fc.mu.Unlock()
				terminalInput.PaymentStatus = model.CanceledFinancialPaymentResultStatus
				terminalInput.FailureCode = nil
				expectedState = model.CanceledPaymentAttemptState
			}

			h.processPaymentResult(terminalInput)
			terminal := h.queryCheckoutPaymentAttempt(contract.ID)
			require.Equal(t, expectedState, terminal.State)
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
			body := fmt.Sprintf(`{"expected_evaluation_generation":%d}`, otpInput.EvaluationGeneration)
			linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", body, http.StatusUnprocessableEntity)
			if action == "deadline" {
				h.clock.Time = contract.EffectivePaymentDeadline()
				status := linkedCheckoutHTTP(t, engine, http.MethodGet, path+"/confirmation-status", "", http.StatusOK)
				require.NotEqual(t, checkoutsessionuc.ConfirmationNextActionRetryPayment, status["next_action"])
				linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/otp-challenges", body, http.StatusConflict)
				require.Equal(t, 1, h.countCheckoutPaymentAttempts(contract.ID))
				require.Equal(t, beforeCalls, h.fc.totalCallCount())
				return
			}

			secondOTP := linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/otp-challenges", body, http.StatusOK)
			require.Equal(t, true, secondOTP["otp_sent"])
			confirmBody := fmt.Sprintf(`{"expected_evaluation_generation":%d,"otp_code":%q}`, otpInput.EvaluationGeneration, recorder.lastCode(t))
			// A malformed HTTP command header cannot consume a valid OTP.
			linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", confirmBody, http.StatusBadRequest, "")
			require.Nil(t, h.queryOTPChallenge(seed.Session.ID).VerifiedAt)
			if action == "credit_reduced" || action == "credit_revoked" {
				challengeBefore := h.queryOTPChallenge(seed.Session.ID)
				exposure := h.creditExposureMinor(seed.CustomerID)
				if action == "credit_reduced" {
					updateCreditAccountLimit(t, seed.CustomerID, 1)
				} else {
					// Change the exact account referenced by this contract, only
					// in the disposable test database, after OTP issuance.
					tag, err := testDB.Exec(h.ctx, `
						UPDATE bnpl.credit_accounts
						SET status='revoked', revoked_at=$2, updated_at=$2, version=version+1
						WHERE id=$1
					`, contract.CreditAccountID, h.clock.Time)
					require.NoError(t, err)
					require.EqualValues(t, 1, tag.RowsAffected())
				}

				linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", confirmBody, http.StatusConflict)
				// The correct code was presented, but this already-visible local
				// credit blocker must not consume it or burn a wrong-code attempt.
				challengeAfter := h.queryOTPChallenge(seed.Session.ID)
				require.Nil(t, challengeAfter.VerifiedAt)
				require.Equal(t, challengeBefore.AttemptCount, challengeAfter.AttemptCount)
				require.Equal(t, challengeBefore.IssueID, challengeAfter.IssueID)
				require.Equal(t, 1, h.countCheckoutPaymentAttempts(contract.ID))
				require.Equal(t, 1, h.fc.committedPaymentCount())
				require.Equal(t, beforeCalls, h.fc.totalCallCount())
				require.Equal(t, exposure, h.creditExposureMinor(seed.CustomerID))
				require.Equal(t, contract.ID, *h.querySession(seed.Session.ID).ContractID)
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
			require.NotNil(t, replacement.RetryOfAttemptID)
			require.Equal(t, attempt.ID, *replacement.RetryOfAttemptID)
			if action == "delayed_retry" {
				h.processPaymentResult(h.buildCheckoutPaymentFailureProcessInput(replacement, updatedContract, "replacement-failed"))
				calls := h.fc.totalCallCount()
				// Network replay of the consumed OTP is a refusal, not authorization.
				linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", confirmBody, http.StatusConflict)
				challenge := h.queryOTPChallenge(seed.Session.ID)
				require.NotNil(t, challenge.NextIssueAt)
				h.clock.Time = challenge.NextIssueAt.UTC()
				linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/otp-challenges", body, http.StatusOK)
				// Even a fresh valid OTP cannot convert the earlier retry command into C.
				staleCommand := fmt.Sprintf(`{"expected_evaluation_generation":%d,"otp_code":%q}`, otpInput.EvaluationGeneration, recorder.lastCode(t))
				linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", staleCommand, http.StatusConflict)
				require.Equal(t, calls, h.fc.totalCallCount())
				require.Equal(t, 2, h.countCheckoutPaymentAttempts(contract.ID))
				require.Equal(t, 2, h.fc.committedPaymentCount())
				// Rejecting a known terminal command must not burn the fresh OTP.
				require.Nil(t, h.queryOTPChallenge(seed.Session.ID).VerifiedAt)
				third := linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", staleCommand, http.StatusOK, "new-retry-after-B")
				require.NotEmpty(t, third["redirect_url"])
				require.Equal(t, 3, h.countCheckoutPaymentAttempts(contract.ID))
				require.Equal(t, 3, h.fc.committedPaymentCount())
				thirdAttempt := h.queryCheckoutPaymentAttempt(contract.ID)
				require.Equal(t, replacement.ID, *thirdAttempt.RetryOfAttemptID)
				return
			}

			h.processPaymentResult(h.buildCheckoutPaymentProcessInput(replacement, updatedContract, "retry-payment-succeeded"))
			completed := h.querySession(seed.Session.ID)
			require.Equal(t, model.VerifyPendingCheckoutSessionStatus, completed.Status)
			require.Equal(t, model.ActiveContractStatus, h.queryContractBySession(completed).Status)
		})
	}
}

// A fresh OTP is not itself a new financial authorization while a submitted
// attempt is still active. The valid challenge remains usable for a replay of
// the known command, with the original financial identity.
func TestE2E_HostedActivePaymentRejectsNewKeyWithoutConsumingOTP(t *testing.T) {
	resetDatabase(t)
	external := newExternalCustomer(t)
	recorder := &recordingNotificationSubmitter{}
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{
		externalCustomerID: external, notificationSubmitter: recorder,
	})
	seed := seedInitialPaymentCheckout(t, h, external)
	otpInput := checkoutsessionuc.RequestExternalOTPInput{
		Token: seed.Session.PublicToken, EvaluationGeneration: seed.Session.EvaluationGeneration,
	}
	firstOTP, err := h.CheckoutSession.RequestExternalOTP(h.ctx, otpInput)
	require.NoError(t, err)

	engine := gin.New()
	engine.Use(middleware.TraceID(tracenoop.New()))
	checkoutsessionrs.RegisterCustomerToken(engine.Group("/api/v1"), h.CheckoutSession, checkoutsessionrs.RegisterOptions{})
	path := "/api/v1/checkout-sessions/" + otpInput.Token.String()
	initialBody := fmt.Sprintf(`{"expected_evaluation_generation":%d,"otp_code":%q}`, otpInput.EvaluationGeneration, recorder.lastCode(t))
	const firstKey = "hosted-active-payment"
	first := linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", initialBody, http.StatusOK, firstKey)
	require.NotEmpty(t, first["redirect_url"])
	linked := h.querySession(seed.Session.ID)
	contract := h.queryContractBySession(linked)
	attempt := h.queryCheckoutPaymentAttempt(contract.ID)
	require.Equal(t, model.SubmittedPaymentAttemptState, attempt.State)

	h.clock.Time = firstOTP.OTPNextIssueAt.UTC()
	otpBody := fmt.Sprintf(`{"expected_evaluation_generation":%d}`, otpInput.EvaluationGeneration)
	linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/otp-challenges", otpBody, http.StatusOK)
	challenge := fmt.Sprintf(`{"expected_evaluation_generation":%d,"otp_code":%q}`, otpInput.EvaluationGeneration, recorder.lastCode(t))
	calls := h.fc.totalCallCount()
	exposure := h.creditExposureMinor(seed.CustomerID)

	linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", challenge, http.StatusConflict, "never-seen-active-key")
	require.Nil(t, h.queryOTPChallenge(seed.Session.ID).VerifiedAt)
	require.Equal(t, calls, h.fc.totalCallCount())
	require.Equal(t, 1, h.countCheckoutPaymentAttempts(contract.ID))
	require.Equal(t, 1, h.fc.committedPaymentCount())
	require.Equal(t, exposure, h.creditExposureMinor(seed.CustomerID))

	replay := linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", challenge, http.StatusOK, firstKey)
	require.Equal(t, first["redirect_url"], replay["redirect_url"])
	require.NotNil(t, h.queryOTPChallenge(seed.Session.ID).VerifiedAt)
	require.Equal(t, attempt.ID, h.queryCheckoutPaymentAttempt(contract.ID).ID)
	require.Equal(t, 1, h.countCheckoutPaymentAttempts(contract.ID))
	require.Equal(t, 1, h.fc.committedPaymentCount())
	require.Equal(t, 1, h.countContractsForDecision(*linked.DecisionID))
	require.Equal(t, exposure, h.creditExposureMinor(seed.CustomerID))
	require.Zero(t, h.fc.committedEntitlementCount())
}

func linkedCheckoutHTTP(t *testing.T, engine *gin.Engine, method, path, body string, want int, keys ...string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if len(keys) > 0 {
		req.Header.Set("Idempotency-Key", keys[0])
	} else {
		req.Header.Set("Idempotency-Key", "linked-expiry-retry-command")
	}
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
