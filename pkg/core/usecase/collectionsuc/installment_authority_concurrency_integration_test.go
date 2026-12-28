//go:build integration && development

package collectionsuc

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/inboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	fc "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
)

// Only the remote status query is faked. The barrier is outside the production
// PostgreSQL transactions; all local identity, locking and result application
// use the real repositories and use case.
type blockedInstallmentAuthority struct {
	fc.Client
	entered chan fc.GetPaymentStatusInput
	release chan struct{}
	status  fc.GetPaymentStatusResult
	once    sync.Once
	calls   atomic.Int32
}

func (c *blockedInstallmentAuthority) GetPaymentStatus(ctx context.Context, in fc.GetPaymentStatusInput) (fc.GetPaymentStatusResult, error) {
	c.calls.Add(1)
	c.once.Do(func() { c.entered <- in })
	select {
	case <-c.release:
		return c.status, nil
	case <-ctx.Done():
		return fc.GetPaymentStatusResult{}, ctx.Err()
	}
}

func TestPostgreSQLInstallmentAuthorityRevalidatesTerminalLocalCancel(t *testing.T) {
	for _, tc := range []struct {
		name     string
		conflict bool
		status   fc.PaymentStatus
	}{
		{"matching_failed", false, fc.FailedPaymentStatus},
		{"matching_canceled", false, fc.CanceledPaymentStatus},
		{"conflicting_failed", true, fc.FailedPaymentStatus},
		{"conflicting_canceled", true, fc.CanceledPaymentStatus},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCollectionsFixture(t)
			customer, installment := f.seed(t)
			f.exec(t, "UPDATE installments SET installment_order=3 WHERE customer_id=$1 AND id<>$2", customer, installment)
			f.exec(t, "UPDATE installments SET installment_order=2 WHERE id=$1", installment)
			f.exec(t, "UPDATE credit_accounts SET limit_amount_minor=1000,exposure_amount_minor=100 WHERE customer_id=$1", customer)
			var contract model.ContractID
			require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT contract_id FROM installments WHERE id=$1", installment).Scan(&contract))
			attemptRepo := paymentattemptrp.New()
			var attempt model.PaymentAttempt
			// Seed the exact locally canceled, financially unresolved precondition
			// via the production repository's creation, reservation and cancel APIs.
			require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					q := attemptRepo.Tx(tx)
					var err error
					attempt, err = q.CreateWithItems(
						ctx,
						contract,
						model.InstallmentID(installment),
						100,
						model.IRRCurrency,
						model.CreatedPaymentAttemptState,
						model.GatewayPaymentChannel,
						uuid.NewString(),
						"sha256:"+fmt.Sprintf("%064x", 1),
						[]model.PaymentAttemptItem{{
							ItemType:    model.PrincipalPaymentAttemptItemType,
							SourceID:    installment,
							AmountMinor: 100,
							Effect:      model.DebitPaymentAttemptItemEffect,
						}},
						f.now,
						f.now,
					)
					if err != nil {
						return err
					}
					for i := 0; i < model.MaxFinancialSessionCreateAttempts; i++ {
						reserved, e := q.IncrementFinancialSessionCreateAttemptCount(ctx, attempt.ID, model.MaxFinancialSessionCreateAttempts, f.now)
						if e != nil {
							return e
						}
						if reserved.FinancialSessionCreateLeaseToken == nil {
							return fmt.Errorf("missing lease token")
						}
						if _, e = q.ClearFinancialSessionCreateLease(ctx, attempt.ID, *reserved.FinancialSessionCreateLeaseToken, f.now); e != nil {
							return e
						}
					}
					attempt, err = q.CancelSessionCreationRetryExhausted(
						ctx,
						attempt.ID,
						model.CreatedPaymentAttemptState,
						f.now,
						f.now,
					)
					return err
				})
			}))
			require.True(t, attempt.IsLocalSessionCreationRetryExhausted())
			require.Nil(t, attempt.FinancialPaymentIntentID)
			intentX := "fc-" + uuid.NewString()
			intentY := intentX
			if tc.conflict {
				intentY = "fc-" + uuid.NewString()
			}
			client := &blockedInstallmentAuthority{
				entered: make(chan fc.GetPaymentStatusInput, 1),
				release: make(chan struct{}),
				status:  fc.GetPaymentStatusResult{PaymentIntentID: intentX, Status: tc.status},
			}
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(client.release) }) }
			defer release()
			result, err := financialcorepaymentresultuc.New(
				f.pool,
				&contractuc.UseCase{},
				&checkoutsessionuc.UseCase{},
				client,
				inboxrp.New(),
				outboxrp.New(),
				attemptRepo,
				contractrp.New(),
				installmentrp.New(),
				installmentchargerp.New(),
				creditaccountrp.New(),
				uuidgen.New(),
				sha256fingerprint.New(),
				"fc.payment.applications",
				"bnpl.audit.events.v1",
				f.clk,
				0,
				metricsnoop.New(),
				mustPaymentResultObserver(t),
			)
			require.NoError(t, err)
			result.WithCollectionsCoordination(customerprofilerp.New(), func(ctx context.Context, id model.CustomerID) error { _, e := f.uc.AssessCustomer(ctx, id); return e })
			input := financialcorepaymentresultuc.ProcessInput{
				EventID:         uuid.NewString(),
				EventType:       "financial_core.payment_result.v1",
				EventVersion:    "1",
				SourceService:   "financial-core",
				RawPayload:      json.RawMessage(`{"wake_up":true}`),
				PaymentPurpose:  model.InstallmentRepaymentFinancialCorePaymentPurpose,
				SourceType:      "bnpl_payment_attempt",
				SourceID:        attempt.ID.String(),
				PaymentIntentID: intentX,
				PaymentStatus:   model.FailedFinancialPaymentResultStatus,
				EventOccurredAt: f.now,
			}
			type outcome struct {
				out financialcorepaymentresultuc.ProcessOutput
				err error
			}
			outcomes := make(chan outcome, 1)
			go func() { out, e := result.Process(f.ctx, input); outcomes <- outcome{out, e} }()
			// Wait until the fallback source lookup and its short transaction have
			// finished. Another physical pool can now bind financial identity.
			select {
			case observed := <-client.entered:
				require.Equal(t, intentX, observed.PaymentIntentID)
				require.Equal(t, attempt.ID.String(), observed.SourceID)
				require.Equal(t, "bnpl_payment_attempt", observed.SourceType)
			case <-time.After(5 * time.Second):
				t.Fatal("status lookup did not reach deterministic barrier")
			}
			other, err := postgres.NewPool(f.ctx, f.pool.Pool.Config())
			require.NoError(t, err)
			defer other.Close()
			require.NoError(t, other.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
				return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					q := attemptRepo.Tx(tx)
					_, e := q.EnrichFinancialPaymentIdentityIfAbsent(
						ctx,
						attempt.ID,
						intentY,
						nil,
						nil,
						f.now,
					)
					return e
				})
			}))
			release()
			var got outcome
			select {
			case got = <-outcomes:
			case <-time.After(5 * time.Second):
				t.Fatal("payment result did not complete")
			}
			require.NoError(t, got.err)
			require.Equal(t, int32(1), client.calls.Load())
			var resolved bool
			var storedIntent, state, inboxState string
			var failureCode *string
			require.NoError(t, other.Pool.QueryRow(f.ctx, "SELECT financial_outcome_resolved,financial_payment_intent_id,state FROM payment_attempts WHERE id=$1", attempt.ID).Scan(&resolved, &storedIntent, &state))
			require.NoError(t, other.Pool.QueryRow(f.ctx, "SELECT status,failure_code FROM integration_inbox WHERE event_id=$1", input.EventID).Scan(&inboxState, &failureCode))
			failure := ""
			if failureCode != nil {
				failure = *failureCode
			}
			t.Logf(
				"result=%s resolved=%v intent_preserved=%v inbox=%s failure=%s",
				got.out.Result,
				resolved,
				storedIntent == intentY,
				inboxState,
				failure,
			)
			require.Equal(t, intentY, storedIntent)
			require.Equal(t, "canceled", state)
			require.Equal(t, 100, f.scalar(t, "SELECT remaining_principal_amount_minor FROM contracts WHERE id=$1", contract))
			require.Equal(t, 100, f.scalar(t, "SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1", customer))
			require.Equal(t, 0, f.scalar(t, "SELECT count(*) FROM installments WHERE id=$1 AND status='paid'", installment))
			require.Equal(t, 0, f.scalar(t, "SELECT count(*) FROM integration_outbox WHERE destination='fc.payment.applications'"))
			if tc.conflict {
				require.False(t, resolved, "a terminal status for an old observed intent must not resolve the newly bound local intent")
				require.Equal(t, financialcorepaymentresultuc.ProcessResultTerminalResultUnmatched, got.out.Result)
				require.Equal(t, "failed", inboxState)
				require.NotNil(t, failureCode)
				require.Equal(t, "payment_reference_mismatch", *failureCode)
				require.Equal(t, 1, f.scalar(t, "SELECT count(*) FROM integration_outbox WHERE destination='bnpl.audit.events.v1' AND message_key=$1 AND payload->'data'->>'reason_code'='payment_reference_mismatch'", attempt.ID.String()))
			} else {
				require.True(t, resolved)
				require.Equal(t, financialcorepaymentresultuc.ProcessResultCancellationRecorded, got.out.Result)
				require.Equal(t, "processed", inboxState)
				before := f.scalar(t, "SELECT count(*) FROM integration_outbox WHERE destination='bnpl.audit.events.v1' AND message_key=$1", attempt.ID.String())
				require.Equal(t, 1, before)
				// Exact replay and, for an authoritative cancellation, independent same-
				// identity replay remain nonmutating. Failed status upon already resolved
				// canceled local state has existing unmatched semantics; don't change it.
				out, e := result.Process(f.ctx, input)
				require.NoError(t, e)
				require.Equal(t, financialcorepaymentresultuc.ProcessResultEventAlreadyProcessed, out.Result)
				require.Equal(t, int32(2), client.calls.Load())
				if tc.status == fc.CanceledPaymentStatus {
					input.EventID = uuid.NewString()
					out, e = result.Process(f.ctx, input)
					require.NoError(t, e)
					require.Equal(t, financialcorepaymentresultuc.ProcessResultEventAlreadyProcessed, out.Result)
					require.Equal(t, int32(3), client.calls.Load())
				}
				require.Equal(t, before, f.scalar(t, "SELECT count(*) FROM integration_outbox WHERE destination='bnpl.audit.events.v1' AND message_key=$1", attempt.ID.String()))
			}
		})
	}
}
