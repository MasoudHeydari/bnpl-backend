//go:build development && integration

package invariants

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/repaymentbatchrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

type collectionPathPerfPort struct {
	*collectionPerfPort
	failGet bool
	observe func(extcollection.Result) extcollection.Result
}

func (p *collectionPathPerfPort) GetByID(ctx context.Context, id string) (extcollection.Result, error) {
	if p.failGet {
		p.calls.Add(1)
		return extcollection.Result{}, context.DeadlineExceeded
	}

	result, err := p.collectionPerfPort.GetByID(ctx, id)
	if err == nil && p.observe != nil {
		result = p.observe(result)
	}

	return result, err
}

// Measures real SQL/transaction/lock boundaries and external port invocations
// for one logical collection. Fixture creation, simulated FC state changes,
// correctness assertions, and state reads are excluded from the measurements.
func TestCollectionPathPerformance(t *testing.T) {
	for _, n := range []int{1, 3, 50} {
		t.Run(fmt.Sprintf("items-%d", n), func(t *testing.T) {
			seed := seedMonthlyCollectionFixtures(t, n)
			f, clk, fc := seed.f, seed.clk, seed.fc
			ctx := f.ctx
			trace := &collectionPerfTrace{}
			cfg := f.pool.Config()
			cfg.ConnConfig.Tracer = trace
			pool, err := postgres.NewPool(ctx, cfg)
			require.NoError(t, err)
			defer pool.Close()

			port := &collectionPathPerfPort{collectionPerfPort: &collectionPerfPort{Client: fc}}
			batches, ids := repaymentbatchrp.New(), uuidgen.New()
			applier, err := repaymentbatchuc.NewDefaultPostedApplier(
				customerprofilerp.New(),
				contractrp.New(),
				installmentrp.New(),
				installmentchargerp.New(),
				creditaccountrp.New(),
				paymentattemptrp.New(),
				batches,
				ids,
				clk,
			)
			require.NoError(t, err)
			uc, err := repaymentbatchuc.New(
				pool,
				batches,
				port,
				financialcommandexecutionrp.New(),
				customerprofilerp.New(),
				installmentrp.New(),
				contractrp.New(),
				creditaccountrp.New(),
				merchantprofilerp.New(),
				installmentchargerp.New(),
				ids,
				applier,
				clk,
				func(context.Context, model.CustomerID) error { return nil },
			)
			require.NoError(t, err)
			resolver, err := repaymentbatchuc.NewPrincipalFinancialInstructionsResolver(ids)
			require.NoError(t, err)
			uc.WithFinancialInstructionsResolver(resolver)

			owner := model.ExternalSubjectID(seed.subject)
			row, err := uc.CreateForCustomer(ctx, owner, seed.selected, uuid.NewString())
			require.NoError(t, err)
			require.Equal(t, model.PreparedRepaymentBatchStatus, row.Status)

			var reversalQuery string
			var reversalArgs []any
			measure := func(path string, run func() error) (int32, error) {
				t.Helper()
				trace.take()
				beforeCalls := port.calls.Load()
				waitBefore := pool.Stat().AcquireDuration()
				start := time.Now()
				runErr := run()
				elapsed := time.Since(start)
				wait := pool.Stat().AcquireDuration() - waitBefore
				observed := trace.take()
				var txCount, locks, reversalStatements int
				for _, q := range observed {
					upper := strings.ToUpper(strings.TrimSpace(q.SQL))
					if strings.HasPrefix(upper, "BEGIN") {
						txCount++
					}
					if strings.Contains(upper, "FOR UPDATE") || strings.Contains(upper, "FOR SHARE") {
						locks++
					}

					if strings.Contains(upper, "INSERT INTO REPAYMENT_BATCH_REVERSAL_OBSERVATIONS") {
						reversalStatements++
						if path == "reversal-first" {
							reversalQuery, reversalArgs = q.SQL, q.Args
						}
					}
				}
				if strings.HasPrefix(path, "reversal-") {
					require.Equal(t, 1, reversalStatements, "all reversal facts share one batched SQL round-trip")
				} else {
					require.Zero(t, reversalStatements, "no reversal insert/check on normal paths")
				}

				calls := port.calls.Load() - beforeCalls
				t.Logf(
					"COLLECTION_PATH_PERF items=%d path=%s sql=%d tx=%d lock_statements=%d rpc=%d reversal_statements=%d elapsed=%s pool_wait=%s",
					n,
					path,
					len(observed),
					txCount,
					locks,
					calls,
					reversalStatements,
					elapsed,
					wait,
				)
				return calls, runErr
			}
			ensureDue := func() {
				t.Helper()
				var due time.Time
				require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT next_reconciliation_at FROM repayment_batches WHERE id=$1", row.ID).Scan(&due))
				require.False(t, due.Before(clk.Now()))
				clk.Time = due
			}
			checkClaims := func(want int) {
				t.Helper()
				var active int
				require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", row.ID).Scan(&active))
				require.Equal(t, want, active)
			}
			urls := extcollection.ReturnURLs{
				Success: "https://local.test/success",
				Failure: "https://local.test/failure",
				Cancel:  "https://local.test/cancel",
			}
			var started extcollection.Result
			calls, err := measure("start", func() error {
				var startErr error
				started, startErr = uc.StartForCustomer(
					ctx,
					owner,
					row.ID,
					"perf-start",
					"sep",
					urls,
				)
				return startErr
			})
			require.NoError(t, err)
			require.NotEmpty(t, started.PaymentLink)
			require.NotEmpty(t, started.PaymentIntentID)
			require.NotEmpty(t, started.PaymentAttemptID)
			require.GreaterOrEqual(t, calls, int32(1))
			checkClaims(n)

			ensureDue()
			calls, err = measure("healthy-reconcile-due", func() error { return uc.ReconcileDue(ctx, 1) })
			require.NoError(t, err)
			require.EqualValues(t, 1, calls)
			checkClaims(n)

			port.failGet = true
			for i := 1; i <= 2; i++ {
				ensureDue()
				calls, err = measure(fmt.Sprintf("transient-retry-%d", i), func() error { return uc.ReconcileDue(ctx, 1) })
				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.EqualValues(t, 1, calls)
				checkClaims(n)
			}

			port.failGet = false
			require.NoError(t, fc.RecordCollectionSEPAccounting(started.CollectionPaymentID, started.PaymentIntentID, started.PaymentAttemptID))
			ensureDue()
			calls, err = measure("authoritative-posting-due", func() error { return uc.ReconcileDue(ctx, 1) })
			require.NoError(t, err)
			require.EqualValues(t, 1, calls)
			checkClaims(0)
			var status model.RepaymentBatchStatus
			require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT status FROM repayment_batches WHERE id=$1", row.ID).Scan(&status))
			require.Equal(t, model.PostedRepaymentBatchStatus, status)

			calls, err = measure("posted-clean-observation", func() error { _, err := uc.Reconcile(ctx, row.ID); return err })
			require.NoError(t, err)
			require.EqualValues(t, 1, calls)

			// Exercise real monthly, multi-contract plans and receipt-first
			// accounting. The isolated FC observation carries independent
			// reversal records only; no ledger compensation is simulated.
			reversalIDs := []string{uuid.NewString(), uuid.NewString()}
			port.observe = func(result extcollection.Result) extcollection.Result {
				result.AggregateRevision++
				result.Status = extcollection.BankReversed
				result.ProviderOutcome = extcollection.ProviderReversed
				result.PostingOutcome = extcollection.ReversalPending
				total := result.AcceptedSnapshot.AmountMinor
				for i, amount := range []uint64{total / 2, total - total/2} {
					result.BankReversals = append(result.BankReversals, extcollection.BankReversalEvidence{
						ReversalID: reversalIDs[i], PaymentAttemptID: result.ReceiptFirstAccounting.AppliedPaymentAttemptID,
						ProviderEvidenceReference: "isolated-provider-evidence-" + reversalIDs[i],
						AmountMinor:               amount, Currency: result.AcceptedSnapshot.Currency, ObservedAt: clk.Now(),
						PostingOutcome: extcollection.ReversalPending,
					})
				}
				return result
			}
			for _, path := range []string{"reversal-first", "reversal-duplicate"} {
				calls, err = measure(path, func() error { _, err := uc.Reconcile(ctx, row.ID); return err })
				require.NoError(t, err)
				require.EqualValues(t, 1, calls)
			}
			checkClaims(0)
			var settlements, observations, distinctIDs int
			var reason string
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_settlements WHERE batch_id=$1`, row.ID).Scan(&settlements))
			require.Equal(t, 1, settlements)
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*),count(DISTINCT reversal_id) FROM repayment_batch_reversal_observations WHERE batch_id=$1`, row.ID).Scan(&observations, &distinctIDs))
			require.Equal(t, 3, observations, "one aggregate and two detail observations, no duplicated delivery")
			require.Equal(t, 2, distinctIDs)
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT status,last_reason_code FROM repayment_batches WHERE id=$1`, row.ID).Scan(&status, &reason))
			require.Equal(t, model.PostedRepaymentBatchStatus, status)
			require.Equal(t, "collection_reversal_pending_review", reason)

			// Explain the actual batched production SQL captured at the pgx
			// boundary, as a duplicate in a disposable rollback-only TX.
			require.NotEmpty(t, reversalQuery)
			explainTx, err := f.pool.Pool.Begin(ctx)
			require.NoError(t, err)
			defer explainTx.Rollback(ctx)
			var explain []byte
			require.NoError(t, explainTx.QueryRow(ctx, `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) `+reversalQuery, reversalArgs...).Scan(&explain))
			t.Logf("COLLECTION_REVERSAL_EXPLAIN items=%d %s", n, explain)
		})
	}
}
