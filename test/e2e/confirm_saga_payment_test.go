//go:build e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	checkoutlifecycle "github.com/parstis/bnpl-backend/pkg/core/event/checkoutlifecycle"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

func TestE2E_ConfirmSaga_Q_InitialPaymentPrepareCreatesPaymentAttempt(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)

	out, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)
	require.True(t, out.PaymentRequired)
	require.NotNil(t, out.Session.ContractID)

	attempt := h.queryCheckoutPaymentAttempt(*out.Session.ContractID)
	require.Equal(t, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose, attempt.Purpose)
	require.NotEqual(t, model.FailedPaymentAttemptState, attempt.State)
}

func TestE2E_ConfirmSaga_R_CollectionObligationAndCreateCheckoutPaymentIdempotent(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)

	out, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)
	require.True(t, out.PaymentRequired)

	contractID := *out.Session.ContractID
	sourceID := contractID.String()
	require.Equal(t, 1, h.fc.callCount(fcCallPrepareCollectionObligation, sourceID))
	require.Equal(t, 1, h.fc.callCount(fcCallCreateCheckoutPayment, sourceID))

	_, err = h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)
	assert.Equal(t, 1, h.fc.callCount(fcCallPrepareCollectionObligation, sourceID))
	assert.Equal(t, 1, h.fc.callCount(fcCallCreateCheckoutPayment, sourceID))
}

func TestE2E_ConfirmSaga_S_LostFCPaymentResponseAfterCommitRecoversOnce(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	var fcPasses atomic.Int32
	var fcClient *controllableCheckoutPaymentClient
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{
		externalCustomerID: externalCustomerID,
		hooks: checkoutsessionuc.ConfirmationSagaHooks{
			BeforeFCSubmit: func(context.Context) error {
				if fcPasses.Add(1) == 1 {
					fcClient.setPaymentLostAfterCommit()
				}

				return nil
			},
		},
	})
	fcClient = h.fc
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)

	_, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	if err != nil {
		h.fc.setPaymentSuccess()
		sagaID := h.findSagaID(seed.Session.ID)
		h.driveSagaUntilIdle(sagaID)
	}

	session := h.querySession(seed.Session.ID)
	require.NotNil(t, session.ContractID)
	require.Equal(t, model.ProcessingCheckoutSessionStatus, session.Status)
	require.Equal(t, 1, h.fc.committedPaymentCount())
	attempt := h.queryCheckoutPaymentAttempt(*session.ContractID)
	var command extcheckoutpayment.CreateCheckoutPaymentInput
	require.NoError(t, json.Unmarshal(attempt.FinancialSessionCreateRequest, &command))
	require.True(t, command.ProviderCodeFrozen)
	require.Equal(t, attempt.IdempotencyKey, command.IdempotencyKey)
	require.Equal(t, attempt.AmountMinor, uint64(command.AmountMinor))
	require.Equal(t, attempt.ContractID.String(), command.SourceID)
	require.GreaterOrEqual(t, h.fc.callCount(fcCallCreateCheckoutPayment, command.SourceID), 2, "lost acknowledgement must actually be replayed")
	require.Equal(t, 1, h.fc.callCount(fcCallPrepareCollectionObligation, command.SourceID), "recovery must not recompute the FC recipient")
	require.NotNil(t, attempt.FinancialPaymentIntentID)
}

func TestE2E_ConfirmSaga_T_ConcurrentConfirmNoDuplicatePaymentSessions(t *testing.T) {
	for _, tc := range []struct {
		name, secondKey string
	}{
		{name: "same_command", secondKey: "initial-A"},
		{name: "distinct_commands", secondKey: "initial-B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetDatabase(t)

			externalCustomerID := newExternalCustomer(t)
			h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
			seed := seedInitialPaymentCheckout(t, h, externalCustomerID)
			first := confirmInputForSeed(seed)
			first.IdempotencyKey = "initial-A"
			second := first
			second.IdempotencyKey = tc.secondKey

			start := make(chan struct{})
			results := make(chan error, 2)
			for _, in := range []checkoutsessionuc.ConfirmInput{first, second} {
				go func() {
					<-start
					_, err := h.CheckoutSession.Confirm(h.ctx, in)
					results <- err
				}()
			}
			close(start)
			for range 2 {
				select {
				case err := <-results:
					if err != nil {
						require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
					}
				case <-time.After(20 * time.Second):
					t.Fatal("initial concurrent confirmation stalled")
				}
			}

			session := h.querySession(seed.Session.ID)
			if session.ContractID == nil {
				h.resumeUntilSessionCompleted(seed.Session.ID)
				session = h.querySession(seed.Session.ID)
			}

			require.NotNil(t, session.ContractID)
			require.NotNil(t, session.ConfirmationAttemptID)
			require.Equal(t, 1, h.countConfirmationSagasForSession(session.ID))
			require.Equal(t, 1, h.countContractsForDecision(*session.DecisionID))
			require.Equal(t, 1, h.countCheckoutPaymentAttempts(*session.ContractID))
			require.Equal(t, 1, h.fc.committedPaymentCount())
			require.Zero(t, h.fc.committedEntitlementCount())
		})
	}
}

func TestE2E_ConfirmSaga_U_PaymentSuccessActivatesContractAndCompletesCheckout(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)

	out, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)
	require.True(t, out.PaymentRequired)

	contractRow := h.queryContractBySession(out.Session)
	attempt := h.queryCheckoutPaymentAttempt(contractRow.ID)

	input := h.buildCheckoutPaymentProcessInput(attempt, contractRow, "fc-event-success-1")
	h.processPaymentResult(input)

	session := h.querySession(seed.Session.ID)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, session.Status)

	contractRow = h.queryContractBySession(session)
	require.Equal(t, model.ActiveContractStatus, contractRow.Status)
}

func TestE2E_ConfirmSaga_V_BrowserReturnDoesNotActivateCheckout(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)

	out, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)
	require.True(t, out.PaymentRequired)

	returnOut, err := h.CheckoutSession.GetReturn(h.ctx, checkoutsessionuc.GetReturnInput{
		CheckoutSessionID:  seed.Session.ID,
		ExternalCustomerID: seed.ExternalCustomerID,
	})
	require.NoError(t, err)
	require.NotEmpty(t, returnOut.ReturnURL)
	require.Equal(t, model.ProcessingCheckoutSessionStatus, returnOut.Session.Status)

	contractRow := h.queryContractBySession(returnOut.Session)
	require.Equal(t, model.PaymentPendingContractStatus, contractRow.Status)
}

func TestE2E_ConfirmSaga_W_DuplicatePaymentSuccessDoesNotDoubleApply(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)

	out, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)

	contractRow := h.queryContractBySession(out.Session)
	attempt := h.queryCheckoutPaymentAttempt(contractRow.ID)

	require.Equal(t, int64(0), h.creditExposureMinor(seed.CustomerID))

	// Payment recognition must consume the quote already pinned at origination,
	// not the new commission assignment.
	var quotedPolicy string
	var quotedFee int64
	require.NoError(t, testDB.QueryRow(h.ctx, `
		SELECT commission_policy_id, commission_amount_minor
		FROM bnpl.merchant_commission_quotes WHERE contract_id = $1
	`, contractRow.ID).Scan(&quotedPolicy, &quotedFee))
	require.Equal(t, int64(200_000), quotedFee)
	require.NoError(t, h.managedStore.Add(managedpolicyfixture.Candidate{
		Family:        merchantcommission.FamilyCode,
		PolicyID:      uuid.NewString(),
		Version:       "1",
		Priority:      2,
		Configuration: json.RawMessage(`{"default_rate_bps":0,"channel_rates":{},"currency":"IRR"}`),
	}))

	input := h.buildCheckoutPaymentProcessInput(attempt, contractRow, "fc-event-dup-success")
	first := h.processPaymentResult(input)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, first.Result)

	replay := h.processPaymentResult(input)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultEventAlreadyProcessed, replay.Result)

	samePayment := h.buildCheckoutPaymentProcessInput(attempt, contractRow, "fc-event-dup-success-other-id")
	second := h.processPaymentResult(samePayment)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultAlreadyApplied, second.Result)

	session := h.querySession(seed.Session.ID)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, session.Status)
	require.Equal(t, contractRow.ID, *session.ContractID)

	activated := h.queryContractBySession(session)
	require.Equal(t, model.ActiveContractStatus, activated.Status)
	require.Equal(t, contractRow.FinancialPaymentIntentID, activated.FinancialPaymentIntentID)

	attempts := h.listCheckoutPaymentAttempts(contractRow.ID)
	require.Len(t, attempts, 1)
	require.Equal(t, attempt.ID, attempts[0].ID)
	require.Equal(t, model.SucceededPaymentAttemptState, attempts[0].State)
	require.Equal(t, attempt.IdempotencyKey, attempts[0].IdempotencyKey)
	require.Equal(t, attempt.AmountMinor, attempts[0].AmountMinor)
	require.Equal(t, attempt.Currency, attempts[0].Currency)

	paidCount, paidAmount := h.countPaidInstallments(contractRow.ID)
	require.Equal(t, 1, paidCount)
	require.Equal(t, int64(attempt.AmountMinor), paidAmount)

	exposureCount, exposureAmount := h.countExposureIncreases(contractRow.ID)
	require.Equal(t, 1, exposureCount)
	require.Greater(t, exposureAmount, int64(0))
	require.Equal(t, exposureAmount, h.creditExposureMinor(seed.CustomerID))

	var actualPolicy string
	var actualFee, netPayout int64
	require.NoError(t, testDB.QueryRow(h.ctx, `
		SELECT c.policy_id, c.commission_amount_minor, p.net_settlement_amount_minor
		FROM bnpl.merchant_commissions c JOIN bnpl.merchant_settlement_plans p
		    ON p.merchant_commission_id = c.id
		WHERE c.contract_id = $1
	`, contractRow.ID).Scan(&actualPolicy, &actualFee, &netPayout))
	require.Equal(t, quotedPolicy, actualPolicy)
	require.Equal(t, quotedFee, actualFee)
	require.Equal(t, int64(confirmSagaTestAmountMinor)-quotedFee, netPayout)
	require.Equal(t, 1, h.fc.committedEntitlementCount())

	// Online FC success requires merchant verification, not automatic completion.
	// The verification event is emitted once per public token despite replays.
	require.Equal(t, 1, h.countOutboxEvents(checkoutlifecycle.EventTypeVerifyPending, session.PublicToken.String()))
	require.Equal(t, 0, h.countOutboxEvents(checkoutlifecycle.EventTypeVerifyPending, seed.Session.ID.String()))
	require.Equal(t, 0, h.countOutboxEvents(checkoutlifecycle.EventTypeCompleted, session.PublicToken.String()))

	status, inboxCount := h.inboxStatus("financial-core", "fc-event-dup-success")
	require.Equal(t, 1, inboxCount)
	require.Equal(t, "processed", status)
	otherStatus, otherCount := h.inboxStatus("financial-core", "fc-event-dup-success-other-id")
	require.Equal(t, 1, otherCount)
	require.Equal(t, "processed", otherStatus)
}

func TestE2E_ConfirmSaga_X_StaleFailureAfterSuccessDoesNotRegress(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)

	out, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)

	contractRow := h.queryContractBySession(out.Session)
	attempt := h.queryCheckoutPaymentAttempt(contractRow.ID)

	success := h.buildCheckoutPaymentProcessInput(attempt, contractRow, "fc-event-success-first")
	h.processPaymentResult(success)

	failure := h.buildCheckoutPaymentFailureProcessInput(attempt, contractRow, "fc-event-failure-late")
	_, err = h.PaymentResult.Process(h.ctx, failure)
	require.NoError(t, err)

	session := h.querySession(seed.Session.ID)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, session.Status)

	contractRow = h.queryContractBySession(session)
	require.Equal(t, model.ActiveContractStatus, contractRow.Status)
}

func TestE2E_ConfirmSaga_Y_TerminalFailureConcurrentRetriesAtMostOneReplacementAttempt(t *testing.T) {
	t.Run("same_command", func(t *testing.T) { testConcurrentCheckoutRetry(t, false) })
	t.Run("distinct_commands", func(t *testing.T) { testConcurrentCheckoutRetry(t, true) })
}

func testConcurrentCheckoutRetry(t *testing.T, distinct bool) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	var replacementArrivals atomic.Int32

	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{
		externalCustomerID: externalCustomerID,
		beforeTerminalCheckoutPaymentReplacement: func(context.Context) error {
			arrived <- struct{}{}
			replacementArrivals.Add(1)
			<-release
			return nil
		},
	})
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)

	out, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)
	require.True(t, out.PaymentRequired)

	contractRow := h.queryContractBySession(out.Session)
	require.Equal(t, model.PaymentPendingContractStatus, contractRow.Status)
	require.Equal(t, 1, h.countContractsForDecision(*out.Session.DecisionID))
	attemptA := h.queryCheckoutPaymentAttempt(contractRow.ID)
	require.Equal(t, model.SubmittedPaymentAttemptState, attemptA.State)
	require.Equal(t, 1, h.countConfirmationSagasForSession(seed.Session.ID))
	originalFCPayments := h.fc.committedPaymentCount()
	require.Equal(t, 1, originalFCPayments)

	failure := h.buildCheckoutPaymentFailureProcessInput(attemptA, contractRow, "fc-event-terminal-failure")
	failureOut := h.processPaymentResult(failure)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultFailureRecorded, failureOut.Result)

	failed := h.listCheckoutPaymentAttempts(contractRow.ID)
	require.Len(t, failed, 1)
	require.Equal(t, attemptA.ID, failed[0].ID)
	require.Equal(t, model.FailedPaymentAttemptState, failed[0].State)
	require.Equal(t, attemptA.IdempotencyKey, failed[0].IdempotencyKey)

	reopened := h.querySession(seed.Session.ID)
	require.Equal(t, model.OpenCheckoutSessionStatus, reopened.Status)
	require.NotNil(t, reopened.ContractID)
	require.Equal(t, contractRow.ID, *reopened.ContractID)
	require.Equal(t, model.PaymentPendingContractStatus, h.queryContractBySession(reopened).Status)

	confirmIn := confirmInputForSeed(seed)
	confirmIn.IdempotencyKey = "concurrent-retry-R1"
	confirmInB := confirmIn
	if distinct {
		confirmInB.IdempotencyKey = "concurrent-retry-R2"
	}
	var (
		wg       sync.WaitGroup
		errA     error
		errB     error
		confirmA checkoutsessionuc.ConfirmOutput
		confirmB checkoutsessionuc.ConfirmOutput
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		confirmA, errA = h.CheckoutSession.Confirm(h.ctx, confirmIn)
	}()
	go func() {
		defer wg.Done()
		confirmB, errB = h.CheckoutSession.Confirm(h.ctx, confirmInB)
	}()

	for i := 0; i < 2; i++ {
		select {
		case <-arrived:

		case <-time.After(20 * time.Second):
			t.Fatal("concurrent replacement barrier was not reached by both Confirm calls")
		}
	}
	close(release)
	wg.Wait()

	require.Equal(t, int32(2), replacementArrivals.Load(), "both confirms must overlap at replacement creation")
	if distinct {
		for _, err := range []error{errA, errB} {
			if err != nil {
				require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
			}
		}
	} else {
		assertAcceptablePaymentRetryConfirm(t, errA)
		assertAcceptablePaymentRetryConfirm(t, errB)
	}
	require.True(
		t,
		errA == nil || errB == nil,
		"at least one retry Confirm must progress: a=%v b=%v",
		errA,
		errB,
	)

	session := h.querySession(seed.Session.ID)
	require.Equal(t, contractRow.ID, *session.ContractID)
	require.Equal(t, model.ProcessingCheckoutSessionStatus, session.Status)
	require.Equal(t, 1, h.countContractsForDecision(*session.DecisionID))
	require.Equal(t, 1, h.countConfirmationSagasForSession(seed.Session.ID))

	attempts := h.listCheckoutPaymentAttempts(contractRow.ID)
	require.Len(t, attempts, 2)
	var (
		original    checkoutPaymentAttemptSnapshot
		replacement checkoutPaymentAttemptSnapshot
		foundA      bool
		foundB      bool
	)
	for _, row := range attempts {
		if row.ID == attemptA.ID {
			original = row
			foundA = true
			continue
		}

		replacement = row
		foundB = true
	}
	require.True(t, foundA)
	require.True(t, foundB)
	require.Equal(t, model.FailedPaymentAttemptState, original.State)
	require.Equal(t, attemptA.IdempotencyKey, original.IdempotencyKey)
	require.NotEqual(t, attemptA.ID, replacement.ID)
	require.NotEqual(t, attemptA.IdempotencyKey, replacement.IdempotencyKey)
	require.Equal(t, model.SubmittedPaymentAttemptState, replacement.State)
	require.Equal(t, attemptA.AmountMinor, replacement.AmountMinor)
	require.Equal(t, attemptA.Currency, replacement.Currency)
	require.Equal(t, contractRow.PayableNowAmountMinor, replacement.AmountMinor)
	require.Equal(t, contractRow.Currency, replacement.Currency)

	keys := h.fc.committedPaymentKeys()
	require.Len(t, keys, 2)
	require.Contains(t, keys, attemptA.IdempotencyKey)
	require.Contains(t, keys, replacement.IdempotencyKey)
	require.Equal(t, 2, h.fc.committedPaymentCount())

	// A delayed duplicate observation of failed A must not reopen checkout
	// while its independently authorized replacement B is processing.
	late := h.buildCheckoutPaymentFailureProcessInput(attemptA, contractRow, "fc-event-terminal-failure-late-after-B")
	_, err = h.PaymentResult.Process(h.ctx, late)
	require.NoError(t, err)
	require.Equal(t, model.ProcessingCheckoutSessionStatus, h.querySession(seed.Session.ID).Status)
	require.Equal(t, 2, h.countCheckoutPaymentAttempts(contractRow.ID))

	if errA == nil {
		require.Equal(t, contractRow.ID, confirmA.Contract.ID)
		require.Equal(t, replacement.IdempotencyKey, confirmA.PaymentAttempt.IdempotencyKey)
	}

	if errB == nil {
		require.Equal(t, contractRow.ID, confirmB.Contract.ID)
		require.Equal(t, replacement.IdempotencyKey, confirmB.PaymentAttempt.IdempotencyKey)
	}
}

// Two commands observe failed A. Even if B fails before the held command
// resumes, it must not be silently retargeted to C.
func TestE2E_CheckoutOverlappingRetryCannotSwitchPredecessor(t *testing.T) {
	resetDatabase(t)
	external := newExternalCustomer(t)
	arrived := make(chan struct{}, 2)
	release := make(chan struct{}, 2)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: external,
		beforeTerminalCheckoutPaymentReplacement: func(context.Context) error {
			arrived <- struct{}{}
			<-release
			return nil
		},
	})
	seed := seedInitialPaymentCheckout(t, h, external)
	input := confirmInputForSeed(seed)
	input.IdempotencyKey = "first-purchase"
	initial, err := h.CheckoutSession.Confirm(h.ctx, input)
	require.NoError(t, err)
	contract := h.queryContractBySession(initial.Session)
	a := h.queryCheckoutPaymentAttempt(contract.ID)
	h.processPaymentResult(h.buildCheckoutPaymentFailureProcessInput(a, contract, "overlap-A-failed"))

	done := make(chan error, 2)
	input.IdempotencyKey = "retry-A1"
	for i := 0; i < 2; i++ {
		in := input
		if i == 1 {
			in.IdempotencyKey = "retry-A2"
		}
		go func() { _, err := h.CheckoutSession.Confirm(h.ctx, in); done <- err }()
	}
	defer close(release)
	for i := 0; i < 2; i++ {
		select {
		case <-arrived:
		case <-time.After(20 * time.Second):
			t.Fatal("both confirms must observe failed A before replacement")
		}
	}

	release <- struct{}{}
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("winning retry did not return")
	}
	b := h.queryCheckoutPaymentAttempt(contract.ID)
	require.NotEqual(t, a.ID, b.ID)
	require.Equal(t, a.ID, *b.RetryOfAttemptID)
	h.processPaymentResult(h.buildCheckoutPaymentFailureProcessInput(b, h.queryContractBySession(h.querySession(seed.Session.ID)), "overlap-B-failed"))
	calls := h.fc.totalCallCount()
	release <- struct{}{}
	select {
	case err := <-done:
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("losing retry did not return")
	}
	require.Equal(t, 2, h.countCheckoutPaymentAttempts(contract.ID))
	require.Equal(t, 2, h.fc.committedPaymentCount())
	require.Equal(t, calls, h.fc.totalCallCount())
	require.Equal(t, 1, h.countContractsForDecision(*initial.Session.DecisionID))
	require.Equal(t, model.OpenCheckoutSessionStatus, h.querySession(seed.Session.ID).Status)
}

func TestE2E_CheckoutClientKeyRetryBurstAndLongLineage(t *testing.T) {
	resetDatabase(t)
	external := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: external})
	seed := seedInitialPaymentCheckout(t, h, external)
	input := confirmInputForSeed(seed)
	input.IdempotencyKey = "burst-initial"
	initial, err := h.CheckoutSession.Confirm(h.ctx, input)
	require.NoError(t, err)
	contract := h.queryContractBySession(initial.Session)
	first := h.queryCheckoutPaymentAttempt(contract.ID)
	h.processPaymentResult(h.buildCheckoutPaymentFailureProcessInput(first, contract, "burst-first-failure"))
	exposure := h.creditExposureMinor(seed.CustomerID)
	const size = 100
	start := make(chan struct{})
	done := make(chan error, size)
	for i := 0; i < size; i++ {
		in := input
		in.IdempotencyKey = fmt.Sprintf("burst-%d", i)
		go func() {
			<-start
			_, err := h.CheckoutSession.Confirm(h.ctx, in)
			done <- err
		}()
	}
	close(start)
	successes := 0
	for i := 0; i < size; i++ {
		select {
		case err := <-done:
			if err == nil {
				successes++
			} else {
				require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
			}
		case <-time.After(60 * time.Second):
			t.Fatal("retry burst stalled")
		}
	}
	require.Equal(t, 1, successes)
	require.Equal(t, 2, h.countCheckoutPaymentAttempts(contract.ID))
	require.Equal(t, 2, h.fc.committedPaymentCount())
	last := h.queryCheckoutPaymentAttempt(contract.ID)
	require.Equal(t, model.SubmittedPaymentAttemptState, last.State)
	require.Equal(t, first.ID, *last.RetryOfAttemptID)
	for i := 0; i < size; i++ {
		currentContract := h.queryContractBySession(h.querySession(seed.Session.ID))
		h.processPaymentResult(h.buildCheckoutPaymentFailureProcessInput(last, currentContract, fmt.Sprintf("lineage-failure-%d", i)))
		input.IdempotencyKey = fmt.Sprintf("lineage-retry-%d", i)
		_, err := h.CheckoutSession.Confirm(h.ctx, input)
		require.NoError(t, err, "retry %d", i)
		next := h.queryCheckoutPaymentAttempt(contract.ID)
		require.NotEqual(t, last.ID, next.ID)
		require.Equal(t, last.ID, *next.RetryOfAttemptID)
		require.Equal(t, last.AmountMinor, next.AmountMinor)
		require.Equal(t, last.Currency, next.Currency)
		last = next
	}
	require.Equal(t, size+2, h.countCheckoutPaymentAttempts(contract.ID))
	require.Equal(t, size+2, h.fc.committedPaymentCount())
	require.Equal(t, 1, h.countContractsForDecision(*initial.Session.DecisionID))
	require.Zero(t, h.fc.committedEntitlementCount())
	require.Equal(t, exposure, h.creditExposureMinor(seed.CustomerID))
}

func assertAcceptablePaymentRetryConfirm(t *testing.T, err error) {
	t.Helper()

	if err == nil {
		return
	}

	var appErr *cerr.Error
	require.ErrorAs(t, err, &appErr)
	switch appErr.MessageKey {
	case "error.payment_session_create_in_progress":
		// The competing Confirm already holds the create lease for this attempt.
		require.Equal(t, cerr.CodeConflict, appErr.Code)
	case "error.checkout_payment_is_in_progress_and_must_be_resolved_first",
		"error.checkout_payment_attempt_superseded_by_newer_retry":
		return

	default:
		t.Fatalf("retry Confirm returned %s (%s): %v", appErr.Code, appErr.MessageKey, err)
	}
}

// A result can arrive between committed session creation and the Confirm
// response. The result consumer must win over the stale request projection.
func TestE2E_CheckoutReplacementFailureBeforeConfirmResponse(t *testing.T) {
	resetDatabase(t)
	external := newExternalCustomer(t)
	var active atomic.Bool
	arrived := make(chan model.PaymentAttemptID, 1)
	release := make(chan struct{})
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: external,
		afterPaymentURL: func(_ context.Context, _ model.ContractID, attempt model.PaymentAttemptID) {
			if active.Load() {
				arrived <- attempt
				<-release
			}
		},
	})
	seed := seedInitialPaymentCheckout(t, h, external)
	initial, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)
	contract := h.queryContractBySession(initial.Session)
	first := h.queryCheckoutPaymentAttempt(contract.ID)
	h.processPaymentResult(h.buildCheckoutPaymentFailureProcessInput(first, contract, "initial-failed"))
	input := confirmInputForSeed(seed)
	input.IdempotencyKey = "explicit-retry-race"
	active.Store(true)
	type outcome struct {
		output checkoutsessionuc.ConfirmOutput
		err    error
	}
	done := make(chan outcome, 1)
	go func() { out, err := h.CheckoutSession.Confirm(h.ctx, input); done <- outcome{out, err} }()
	select {
	case id := <-arrived:
		attempt := h.queryCheckoutPaymentAttempt(contract.ID)
		require.Equal(t, id, attempt.ID)
		current := h.queryContractBySession(h.querySession(seed.Session.ID))
		h.processPaymentResult(h.buildCheckoutPaymentFailureProcessInput(attempt, current, "replacement-failed-before-response"))
	case <-time.After(15 * time.Second):
		close(release)
		t.Fatal("payment URL barrier was not reached")
	}
	close(release)
	select {
	case result := <-done:
		if result.err == nil {
			require.False(t, result.output.PaymentRequired)
			require.Empty(t, result.output.Payment.PaymentLink)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Confirm did not finish")
	}
	require.Equal(t, model.OpenCheckoutSessionStatus, h.querySession(seed.Session.ID).Status)
	require.Equal(t, 2, h.countCheckoutPaymentAttempts(contract.ID))
	require.Equal(t, model.FailedPaymentAttemptState, h.queryCheckoutPaymentAttempt(contract.ID).State)
}

func TestE2E_CheckoutInitialFailureBeforeSagaSubmissionAckAllowsExplicitRetry(t *testing.T) {
	resetDatabase(t)
	external := newExternalCustomer(t)
	var active atomic.Bool
	active.Store(true)
	arrived := make(chan model.PaymentAttemptID, 1)
	release := make(chan struct{})
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: external,
		afterPaymentURL: func(_ context.Context, _ model.ContractID, attempt model.PaymentAttemptID) {
			if active.Load() {
				arrived <- attempt
				<-release
			}
		},
	})
	seed := seedInitialPaymentCheckout(t, h, external)
	first := confirmInputForSeed(seed)
	first.IdempotencyKey = "initial-confirm-before-ack"
	done := make(chan error, 1)
	go func() { _, err := h.CheckoutSession.Confirm(h.ctx, first); done <- err }()
	var firstID model.PaymentAttemptID
	select {
	case firstID = <-arrived:
		contract := h.queryContractBySession(h.querySession(seed.Session.ID))
		attempt := h.queryCheckoutPaymentAttempt(contract.ID)
		require.Equal(t, firstID, attempt.ID)
		h.processPaymentResult(h.buildCheckoutPaymentFailureProcessInput(attempt, contract, "initial-failed-before-saga-ack"))
	case <-time.After(15 * time.Second):
		close(release)
		t.Fatal("initial payment URL barrier not reached")
	}
	active.Store(false)
	close(release)
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("initial confirm did not return")
	}
	require.Equal(t, model.OpenCheckoutSessionStatus, h.querySession(seed.Session.ID).Status)
	status, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, checkoutsessionuc.GetExternalConfirmationStatusInput{Token: seed.Session.PublicToken})
	require.NoError(t, err)
	require.Equal(t, checkoutsessionuc.ConfirmationNextActionRetryPayment, status.NextAction)
	retry := first
	retry.IdempotencyKey = "new-explicit-command"
	out, err := h.CheckoutSession.Confirm(h.ctx, retry)
	require.NoError(t, err)
	require.True(t, out.PaymentRequired)
	require.Equal(t, 2, h.countCheckoutPaymentAttempts(out.Contract.ID))
}
