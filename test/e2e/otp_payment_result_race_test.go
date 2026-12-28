//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantoutletrp"
	tracenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
)

// A real PostgreSQL AFTER UPDATE trigger gates the writer *inside* its
// transaction, while it holds its actual application row locks. The controller
// owns a session-level advisory lock on a separate connection. A waiter is
// identified by pg_blocking_pids, not by an assumed interval of elapsed time.
// This neither changes any business row nor replaces its transaction semantics.
type otpResultSQLGate struct {
	waiterPID func() int32
	release   func()
}

func newOTPResultSQLGate(t *testing.T, table, column, predicate string, key int64) otpResultSQLGate {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// Identifiers and predicates are fixed literals supplied by this test.
	name := fmt.Sprintf("e2e_otp_result_gate_%d", key)
	_, err := testDB.Exec(ctx, fmt.Sprintf(`
CREATE FUNCTION bnpl.%[1]s() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(%[2]d);
    RETURN NEW;
END $$;
CREATE TRIGGER %[1]s AFTER UPDATE OF %[3]s ON bnpl.%[4]s
    FOR EACH ROW WHEN (%[5]s) EXECUTE FUNCTION bnpl.%[1]s();
`, name, key, column, table, predicate))
	require.NoError(t, err)

	controller, err := testDB.Acquire(ctx)
	require.NoError(t, err)
	var pid int32
	require.NoError(t, controller.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid))
	_, err = controller.Exec(ctx, `SELECT pg_advisory_lock($1)`, key)
	require.NoError(t, err)

	var once sync.Once
	release := func() {
		once.Do(func() {
			unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer unlockCancel()
			_, unlockErr := controller.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, key)
			require.NoError(t, unlockErr)
			controller.Release()
		})
	}

	t.Cleanup(func() {
		release()
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer dropCancel()
		_, dropErr := testDB.Exec(dropCtx, fmt.Sprintf(`DROP TRIGGER %s ON bnpl.%s; DROP FUNCTION bnpl.%s()`, name, table, name))
		require.NoError(t, dropErr)
	})

	return otpResultSQLGate{waiterPID: func() int32 {
		return waitOTPResultBlockedBackend(t, pid, nil)
	}, release: release}
}

func waitOTPResultBlockedBackend(t *testing.T, ownerPID int32, finished <-chan struct{}) int32 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var pid int32
		err := testDB.QueryRow(ctx, `
SELECT COALESCE(min(pid), 0)::int FROM pg_stat_activity
WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid))
`, ownerPID).Scan(&pid)
		require.NoError(t, err)
		if pid != 0 {
			return pid
		}

		select {
		case <-ticker.C:

		case <-finished:
			return 0

		case <-ctx.Done():
			t.Fatalf("no real PostgreSQL waiter for backend %d", ownerPID)
		}
	}
}

// A correct code with an unseen key while A is active is rejected before
// MarkVerified. Hold its challenge row from an independent SQL transaction
// to prove the actual Confirm obtained its preceding locks before the result.
// This also exercises an interleaving that never writes verified_at.
func lockOTPResultChallenge(t *testing.T, session model.CheckoutSessionID) otpResultSQLGate {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	controller, err := testDB.Acquire(ctx)
	require.NoError(t, err)
	tx, err := controller.Begin(ctx)
	require.NoError(t, err)
	var pid int32
	require.NoError(t, tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid))
	var id string
	require.NoError(t, tx.QueryRow(ctx, `SELECT id::text FROM bnpl.otp_challenges WHERE subject_key=$1 FOR UPDATE`, session.String()).Scan(&id))
	require.NotEmpty(t, id)

	var once sync.Once
	release := func() {
		once.Do(func() {
			unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer unlockCancel()
			require.NoError(t, tx.Commit(unlockCtx))
			controller.Release()
		})
	}

	t.Cleanup(release)
	return otpResultSQLGate{waiterPID: func() int32 { return waitOTPResultBlockedBackend(t, pid, nil) }, release: release}
}

// POS fixture isolation: the production GPS scalar lookup currently panics in
// RowToStructByName (GetEnabledPosGpsIDByOutletID, unrelated to OTP). This
// test-only decorator executes its exact SQL against the real enabled physical
// outlet mapping with the correct result shape. All other methods delegate to
// the existing repository. The test does not claim that adapter defect is fixed.
type otpResultPOSOutletRepo struct{ repo.MerchantOutlet }

type otpResultPOSOutletQueryer struct {
	repo.MerchantOutletConnQueryer
	conn *postgres.Conn
}

func (r otpResultPOSOutletRepo) Conn(c repo.Conn) repo.MerchantOutletConnQueryer {
	return otpResultPOSOutletQueryer{MerchantOutletConnQueryer: r.MerchantOutlet.Conn(c), conn: postgres.MustConn(c)}
}

func (q otpResultPOSOutletQueryer) GetEnabledPosGpsIDByOutletID(ctx context.Context, outletID model.MerchantOutletID) (model.ExternalPosGpsID, error) {
	type row struct {
		ID model.ExternalPosGpsID `db:"external_pos_gps_id"`
	}

	const query = `
SELECT t.external_pos_gps_id
FROM merchant_pos_terminals t
JOIN merchant_outlets o ON o.id = t.merchant_outlet_id
WHERE t.merchant_outlet_id = $1
  AND t.enabled = true
  AND o.presences @> '["PHYSICAL"]'::jsonb
ORDER BY t.created_at ASC, t.external_pos_gps_id ASC
LIMIT 1
`
	mapped, err := postgres.QueryOne[row](ctx, q.conn, "get enabled pos gps id by outlet id", query, outletID)
	return mapped.ID, err
}

type otpResultActorKey struct{}

// For the gap after successful OTP COMMIT, this narrow test-only pool pauses
// the confirm goroutine after the real Conn callback has returned successfully.
// A separate committed-state read detects the OTP row; there is no fake commit
// and the normal Postgres Conn/Tx implementation is never replaced.
type otpResultAfterCommitPool struct {
	repo.Pool
	session model.CheckoutSessionID
	armed   bool
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (p *otpResultAfterCommitPool) Conn(ctx context.Context, handler repo.ConnHandler) error {
	err := p.Pool.Conn(ctx, handler)
	if err != nil || !p.armed || ctx.Value(otpResultActorKey{}) == nil {
		return err
	}

	var verified bool
	if err := testDB.QueryRow(ctx, `SELECT verified_at IS NOT NULL FROM bnpl.otp_challenges WHERE subject_key=$1`, p.session.String()).Scan(&verified); err != nil {
		return err
	}

	if verified {
		p.once.Do(func() {
			close(p.entered)
			select {
			case <-p.release:

			case <-ctx.Done():
			}
		})
	}

	return ctx.Err()
}

func TestE2E_HostedOTPPaymentResultRace(t *testing.T) {
	for _, scenario := range []string{"result_first", "result_first_unseen", "otp_first", "otp_first_unseen", "after_otp_commit", "simultaneous", "duplicate_failure_retry", "recovery", "pending_recovery_unseen"} {
		t.Run(scenario, func(t *testing.T) {
			resetDatabase(t)
			external := newExternalCustomer(t)
			recorder := &recordingNotificationSubmitter{}
			pool := &otpResultAfterCommitPool{Pool: &postgres.Pool{Pool: testDB}, entered: make(chan struct{}), release: make(chan struct{})}
			channel := model.OnlinePurchaseChannel
			opts := confirmSagaHarnessOptions{externalCustomerID: external, notificationSubmitter: recorder, pool: pool}
			if scenario == "result_first" || scenario == "otp_first_unseen" || scenario == "recovery" {
				channel = model.POSPurchaseChannel
				opts.checkoutMerchantOutlet = otpResultPOSOutletRepo{MerchantOutlet: merchantoutletrp.New()}
			}

			h := newConfirmSagaHarness(t, opts)
			ctx, cancel := context.WithTimeout(h.ctx, 45*time.Second)
			defer cancel()
			// Match production Bootstrap's customer -> contract -> installment
			// settlement lock. The Collections reassessment callback is used by
			// installment repayment; this test exercises checkout-first results.
			h.PaymentResult.WithCollectionsCoordination(h.repos.CustomerProfile, func(context.Context, model.CustomerID) error { return nil })
			seed := seedInitialPaymentCheckoutForChannel(t, h, external, channel)
			require.Equal(t, channel, seed.Session.PurchaseChannel)
			pool.session = seed.Session.ID
			otpInput := checkoutsessionuc.RequestExternalOTPInput{Token: seed.Session.PublicToken, EvaluationGeneration: seed.Session.EvaluationGeneration}
			firstOTP, err := h.CheckoutSession.RequestExternalOTP(h.ctx, otpInput)
			require.NoError(t, err)
			const originalKey = "otp-result-original"
			engine := gin.New()
			engine.Use(middleware.TraceID(tracenoop.New()))
			checkoutsessionrs.RegisterCustomerToken(engine.Group("/api/v1"), h.CheckoutSession, checkoutsessionrs.RegisterOptions{})
			path := "/api/v1/checkout-sessions/" + otpInput.Token.String()
			body := fmt.Sprintf(`{"evaluation_generation":%d,"otp":%q}`, otpInput.EvaluationGeneration, recorder.lastCode(t))
			first := linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/confirm", body, http.StatusOK, originalKey)
			require.NotEmpty(t, first["redirect_url"])
			linked := h.querySession(seed.Session.ID)
			contract := h.queryContractBySession(linked)
			attempt := h.queryCheckoutPaymentAttempt(contract.ID)
			require.Equal(t, model.SubmittedPaymentAttemptState, attempt.State)
			require.Zero(t, h.creditExposureMinor(seed.CustomerID))
			require.Equal(t, 1, otpResultClaims(t, seed.Session.ID))
			key := originalKey
			if scenario == "result_first_unseen" || scenario == "otp_first_unseen" || scenario == "pending_recovery_unseen" {
				key = "unseen-active-key"
			}

			var resultInput financialcorepaymentresultuc.ProcessInput
			if scenario == "duplicate_failure_retry" {
				resultInput = h.buildCheckoutPaymentFailureProcessInput(attempt, contract, "otp-race-failed")
				firstFailure := h.processPaymentResult(resultInput)
				require.Equal(t, financialcorepaymentresultuc.ProcessResultFailureRecorded, firstFailure.Result)
				failed := h.queryCheckoutPaymentAttempt(contract.ID)
				require.True(t, failed.FinancialOutcomeResolved)
				key = "otp-result-new-retry"
			}

			h.clock.Time = firstOTP.OTPNextIssueAt.UTC()
			otpBody := fmt.Sprintf(`{"evaluation_generation":%d}`, otpInput.EvaluationGeneration)
			issued := linkedCheckoutHTTP(t, engine, http.MethodPost, path+"/otp", otpBody, http.StatusOK)
			require.Equal(t, true, issued["otp_sent"])
			challengeBeforeWrongCode := h.queryOTPChallenge(seed.Session.ID)
			wrongCode := "111111"
			if wrongCode == recorder.lastCode(t) {
				wrongCode = "222222"
			}

			_, err = h.CheckoutSession.ConfirmExternal(h.ctx, checkoutsessionuc.ConfirmExternalInput{Token: otpInput.Token, EvaluationGeneration: otpInput.EvaluationGeneration, IdempotencyKey: key, OTP: wrongCode})
			require.Error(t, err)
			beforeOTP := h.queryOTPChallenge(seed.Session.ID)
			require.Equal(t, challengeBeforeWrongCode.AttemptCount+1, beforeOTP.AttemptCount)
			require.Nil(t, beforeOTP.VerifiedAt)
			require.NotNil(t, beforeOTP.IssueID)
			if scenario != "duplicate_failure_retry" && scenario != "pending_recovery_unseen" {
				resultInput = h.buildCheckoutPaymentProcessInput(attempt, contract, "otp-race-succeeded")
			}

			input := checkoutsessionuc.ConfirmExternalInput{Token: otpInput.Token, EvaluationGeneration: otpInput.EvaluationGeneration, IdempotencyKey: key, OTP: recorder.lastCode(t)}
			confirmDone, resultDone := make(chan error, 1), make(chan error, 1)
			confirmFinished := make(chan struct{})
			start := make(chan struct{})
			var startOnce sync.Once
			releaseStart := func() { startOnce.Do(func() { close(start) }) }
			defer releaseStart()
			startConfirm := func() {
				go func() {
					<-start
					_, confirmErr := h.CheckoutSession.ConfirmExternal(context.WithValue(ctx, otpResultActorKey{}, true), input)
					confirmDone <- confirmErr
					close(confirmFinished)
				}()
			}
			startResult := func() {
				go func() {
					<-start
					var resultErr error
					if scenario == "recovery" || scenario == "pending_recovery_unseen" {
						_, resultErr = h.PaymentResult.RecoverByGetPaymentStatus(ctx, financialcorepaymentresultuc.RecoverByGetPaymentStatusInput{PaymentAttemptID: attempt.ID})
					} else {
						_, resultErr = h.PaymentResult.Process(ctx, resultInput)
					}

					resultDone <- resultErr
				}()
			}
			if scenario == "result_first" || scenario == "result_first_unseen" || scenario == "after_otp_commit" {
				if scenario == "after_otp_commit" {
					pool.armed = true
					startConfirm()
					releaseStart()
					select {
					case <-pool.entered:

					case <-ctx.Done():
						t.Fatal("OTP commit not observed")
					}
					require.NotNil(t, h.queryOTPChallenge(seed.Session.ID).VerifiedAt)
				}

				gate := newOTPResultSQLGate(t, "payment_attempts", "state", "OLD.state IS DISTINCT FROM NEW.state AND NEW.state = 'succeeded'", 72410)
				startResult()
				releaseStart()
				resultPID := gate.waiterPID()
				if scenario == "result_first" || scenario == "result_first_unseen" {
					startConfirm()
					confirmPID := waitOTPResultBlockedBackend(t, resultPID, nil)
					t.Logf("result backend %d holds transaction; confirm backend %d waiting", resultPID, confirmPID)
				} else {
					close(pool.release)
					// Confirm sees an OTP committed and success not yet committed.
					// It contends on result-owned rows in the next transaction.
					confirmPID := waitOTPResultBlockedBackend(t, resultPID, confirmFinished)
					if confirmPID != 0 {
						t.Logf("consumed OTP visible; result backend %d blocks confirm backend %d", resultPID, confirmPID)
					} else {
						t.Logf("consumed OTP visible; linked confirm finished while result backend %d remained gated", resultPID)
					}
				}

				gate.release()
			} else if scenario == "simultaneous" {
				startConfirm()
				startResult()
				releaseStart()
			} else {
				var gate otpResultSQLGate
				if scenario == "otp_first_unseen" || scenario == "pending_recovery_unseen" {
					gate = lockOTPResultChallenge(t, seed.Session.ID)
				} else {
					gate = newOTPResultSQLGate(t, "otp_challenges", "verified_at", "OLD.verified_at IS NULL AND NEW.verified_at IS NOT NULL", 72411)
				}

				startConfirm()
				releaseStart()
				otpPID := gate.waiterPID()
				startResult()
				resultPID := waitOTPResultBlockedBackend(t, otpPID, nil)
				t.Logf("OTP backend %d holds transaction; result backend %d waiting", otpPID, resultPID)
				gate.release()
			}

			var confirmErr, resultErr error
			select {
			case confirmErr = <-confirmDone:

			case <-ctx.Done():
				t.Fatal("Confirm did not finish")
			}
			select {
			case resultErr = <-resultDone:

			case <-ctx.Done():
				t.Fatal("Payment result did not finish")
			}
			t.Logf("confirm error=%v; result error=%v", confirmErr, resultErr)
			require.False(t, containsDeadlock(confirmErr), "confirm deadlock: %v", confirmErr)
			require.False(t, containsDeadlock(resultErr), "result deadlock: %v", resultErr)
			afterOTP := h.queryOTPChallenge(seed.Session.ID)
			require.Equal(t, beforeOTP.AttemptCount, afterOTP.AttemptCount)
			if scenario == "pending_recovery_unseen" {
				require.ErrorIs(t, resultErr, financialcorepaymentresultuc.ErrPaymentStillInFlight)
				require.True(t, cerr.IsCode(confirmErr, cerr.CodeConflict), "expected unseen active command conflict: %v", confirmErr)
				require.Nil(t, afterOTP.VerifiedAt)
				require.Equal(t, beforeOTP.IssueID, afterOTP.IssueID)
				require.Equal(t, beforeOTP.Verifier, afterOTP.Verifier)
				require.Equal(t, model.SubmittedPaymentAttemptState, h.queryCheckoutPaymentAttempt(contract.ID).State)
				require.Equal(t, 1, h.countCheckoutPaymentAttempts(contract.ID))
				require.Equal(t, 1, h.fc.committedPaymentCount())
				require.Zero(t, h.fc.committedEntitlementCount())
				require.Zero(t, h.creditExposureMinor(seed.CustomerID))
				require.Equal(t, 1, otpResultClaims(t, seed.Session.ID))
				require.Equal(t, model.ProcessingCheckoutSessionStatus, h.querySession(seed.Session.ID).Status)
				return
			}

			require.NoError(t, resultErr)
			if scenario == "duplicate_failure_retry" {
				require.NoError(t, confirmErr)
				require.NotNil(t, afterOTP.VerifiedAt)
				require.Nil(t, afterOTP.Verifier)
				replacement := h.queryCheckoutPaymentAttempt(contract.ID)
				require.Equal(t, &attempt.ID, replacement.RetryOfAttemptID)
				require.Equal(t, model.SubmittedPaymentAttemptState, replacement.State)
				require.Equal(t, 2, h.countCheckoutPaymentAttempts(contract.ID))
				require.Equal(t, 2, h.fc.committedPaymentCount())
				require.Equal(t, 1, otpResultClaims(t, seed.Session.ID))
				require.Zero(t, h.creditExposureMinor(seed.CustomerID))
				require.Zero(t, h.fc.committedEntitlementCount())
				require.Equal(t, model.ProcessingCheckoutSessionStatus, h.querySession(seed.Session.ID).Status)
				status, inboxCount := h.inboxStatus("financial-core", resultInput.EventID)
				require.Equal(t, "processed", status)
				require.Equal(t, 1, inboxCount)
				_, err = h.CheckoutSession.ConfirmExternal(ctx, input)
				require.Error(t, err, "consumed OTP cannot authorize another retry")
				require.Equal(t, 2, h.countCheckoutPaymentAttempts(contract.ID))
				require.Equal(t, 2, h.fc.committedPaymentCount())
				t.Logf("duplicate terminal evidence: processed inbox=1, attempts=2, sessions=2, exposure=0, active claim=1, entitlements=0")
				return
			}

			if confirmErr != nil {
				require.True(t, cerr.IsCode(confirmErr, cerr.CodeConflict), "expected public conflict, got %v", confirmErr)
			}
			if scenario == "result_first" || scenario == "result_first_unseen" || scenario == "otp_first_unseen" {
				require.Error(t, confirmErr)
				require.Nil(t, afterOTP.VerifiedAt)
				require.Equal(t, beforeOTP.IssueID, afterOTP.IssueID)
				require.Equal(t, beforeOTP.Verifier, afterOTP.Verifier)
			} else if scenario != "simultaneous" {
				require.NotNil(t, afterOTP.VerifiedAt)
				require.Nil(t, afterOTP.Verifier)
			}

			assertOTPResultSuccess(t, h, seed, contract, attempt)
			// The same OTP/key and an unseen payment key must not authorize a
			// new payment after success, including after a lost HTTP response.
			_, err = h.CheckoutSession.ConfirmExternal(ctx, input)
			require.Error(t, err)
			input.IdempotencyKey = "never-seen-after-success"
			_, err = h.CheckoutSession.ConfirmExternal(ctx, input)
			require.Error(t, err)
			_, err = h.CheckoutSession.RequestExternalOTP(ctx, otpInput)
			require.Error(t, err)
			replay := h.processPaymentResult(resultInput)
			require.Contains(t, []financialcorepaymentresultuc.ProcessResult{financialcorepaymentresultuc.ProcessResultAlreadyApplied, financialcorepaymentresultuc.ProcessResultEventAlreadyProcessed}, replay.Result)
			status, inboxCount := h.inboxStatus("financial-core", resultInput.EventID)
			require.Equal(t, "processed", status)
			require.Equal(t, 1, inboxCount)
			assertOTPResultSuccess(t, h, seed, contract, attempt)
			poll := linkedCheckoutHTTP(t, engine, http.MethodGet, path+"/confirmation-status", "", http.StatusOK)
			require.Equal(t, string(model.VerifyPendingCheckoutSessionStatus), poll["status"])
			require.Equal(t, checkoutsessionuc.ConfirmationNextActionCompleteHostedReturn, poll["next_action"])
		})
	}
}

func otpResultClaims(t *testing.T, session model.CheckoutSessionID) int {
	t.Helper()
	var count int
	require.NoError(t, testDB.QueryRow(context.Background(), `SELECT count(*) FROM bnpl.credit_owner_checkout_claims WHERE checkout_session_id=$1 AND released_at IS NULL`, session).Scan(&count))
	return count
}

func assertOTPResultSuccess(t *testing.T, h *confirmSagaHarness, seed confirmSagaSeed, contract model.Contract, attempt model.PaymentAttempt) {
	t.Helper()
	linked := h.querySession(seed.Session.ID)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, linked.Status)
	require.Equal(t, &contract.ID, linked.ContractID)
	require.Equal(t, model.ActiveContractStatus, h.queryContractBySession(linked).Status)
	stored := h.queryCheckoutPaymentAttempt(contract.ID)
	require.Equal(t, attempt.ID, stored.ID)
	require.Equal(t, attempt.IdempotencyKey, stored.IdempotencyKey)
	require.Equal(t, model.SucceededPaymentAttemptState, stored.State)
	require.NotNil(t, stored.AppliedAt)
	require.Equal(t, attempt.FinancialPaymentIntentID, stored.FinancialPaymentIntentID)
	require.Equal(t, attempt.AmountMinor, stored.AmountMinor)
	require.Equal(t, 1, h.countCheckoutPaymentAttempts(contract.ID))
	require.Equal(t, 1, h.countContractsForDecision(*linked.DecisionID))
	require.Equal(t, 1, h.fc.committedPaymentCount())
	require.Equal(t, 1, h.fc.committedEntitlementCount())
	paidCount, paidAmount := h.countPaidInstallments(contract.ID)
	require.Equal(t, 1, paidCount)
	require.Equal(t, int64(attempt.AmountMinor), paidAmount)
	exposureCount, exposure := h.countExposureIncreases(contract.ID)
	require.Equal(t, 1, exposureCount)
	require.Greater(t, exposure, int64(0))
	require.Equal(t, exposure, h.creditExposureMinor(seed.CustomerID))
	require.Zero(t, otpResultClaims(t, seed.Session.ID))
	t.Logf("durable attempt=%s, paid=%d, exposure=%d, active_claims=0, payment_sessions=1, entitlements=1, FC calls=%d", stored.ID, paidAmount, exposure, h.fc.totalCallCount())
}
