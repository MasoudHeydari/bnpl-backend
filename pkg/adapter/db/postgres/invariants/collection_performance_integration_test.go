//go:build development && integration

package invariants

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

// Actual PostgreSQL protocol boundary measurements, excluding fixture setup.
type collectionPerfTrace struct {
	mu      sync.Mutex
	queries []pgx.TraceQueryStartData
}

func (tr *collectionPerfTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.queries = append(tr.queries, pgx.TraceQueryStartData{SQL: data.SQL, Args: append([]any(nil), data.Args...)})
	return ctx
}
func (*collectionPerfTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
func (tr *collectionPerfTrace) take() []pgx.TraceQueryStartData {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	out := tr.queries
	tr.queries = nil
	return out
}

type collectionPerfPort struct {
	extcollection.Client
	calls atomic.Int32
}

func (p *collectionPerfPort) Prepare(ctx context.Context, plan collectionpayment.Plan, key string) (extcollection.Result, error) {
	p.calls.Add(1)
	return p.Client.Prepare(ctx, plan, key)
}
func (p *collectionPerfPort) Start(ctx context.Context, id, key, provider string, urls extcollection.ReturnURLs, rev int64) (extcollection.Result, error) {
	p.calls.Add(1)
	return p.Client.Start(ctx, id, key, provider, urls, rev)
}
func (p *collectionPerfPort) GetByID(ctx context.Context, id string) (extcollection.Result, error) {
	p.calls.Add(1)
	return p.Client.GetByID(ctx, id)
}
func (p *collectionPerfPort) GetBySource(ctx context.Context, id uuid.UUID) (extcollection.Result, error) {
	p.calls.Add(1)
	return p.Client.GetBySource(ctx, id)
}

type monthlyCollectionFixture struct {
	f                *fixture
	clk              *clock.Fixed
	fc               *financialcorefake.Client
	subject          uuid.UUID
	merchant         uuid.UUID
	externalCustomer uuid.UUID
	selected         []model.InstallmentID
}

// seedMonthlyCollectionFixtures creates the existing legitimate one-installment
// monthly contract shape; queue and performance regressions share this setup.
func seedMonthlyCollectionFixtures(t *testing.T, n int) monthlyCollectionFixture {
	t.Helper()
	f := newFixtureWithInstallmentShape(t, true, 1, 1, 100, model.PayNextMonthCreditKind)
	ctx := f.ctx
	now := time.Now().UTC().Truncate(time.Microsecond)
	clk := clock.NewFixed(now, time.UTC)
	var externalCustomer, subject, merchant, account uuid.UUID
	require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT p.external_customer_id,p.external_subject_id,m.external_merchant_id,c.credit_account_id FROM contracts c JOIN customer_profiles p ON p.id=c.customer_id JOIN merchant_profiles m ON m.id=c.merchant_profile_id WHERE c.id=$1`, f.contract).Scan(&externalCustomer, &subject, &merchant, &account))
	f.exec(t, "UPDATE credit_accounts SET limit_amount_minor=$2,exposure_amount_minor=$2 WHERE id=$1", account, 100*n)
	fc, err := financialcorefake.New(financialcorefake.Config{}, &clk)
	require.NoError(t, err)
	selected := make([]model.InstallmentID, 0, n)
	for i := 0; i < n; i++ {
		contract, installment := f.contract, f.installment
		if i != 0 {
			decision := uuid.New()
			contract, installment = uuid.New(), uuid.New()
			f.exec(t, `INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,decided_at,idempotency_key,idempotency_fingerprint)
SELECT $1,d.type,d.target_type,d.target_id,d.outcome,d.reason_codes,d.policy_id,d.policy_version,d.jurisdiction,d.actor_type,d.decided_at,$2,d.idempotency_fingerprint FROM decisions d JOIN contracts c ON c.decision_id=d.id WHERE c.id=$3`, decision, uuid.NewString(), f.contract)
			f.exec(t, `INSERT INTO contracts(id,decision_id,checkout_key,customer_id,credit_account_id,merchant_profile_id,purchase_channel,credit_kind,financing_plan_version_id,financing_plan_code,agreement_id,agreement_template_id,agreement_template_version,currency,requested_amount_minor,approved_financed_amount_minor,installment_count,payable_now_amount_minor,remaining_principal_amount_minor,status,expires_at,activated_at)
SELECT $1,$2,$3,customer_id,credit_account_id,merchant_profile_id,purchase_channel,credit_kind,financing_plan_version_id,financing_plan_code,agreement_id,agreement_template_id,agreement_template_version,currency,requested_amount_minor,approved_financed_amount_minor,installment_count,payable_now_amount_minor,remaining_principal_amount_minor,status,expires_at,activated_at FROM contracts WHERE id=$4`, contract, decision, uuid.NewString(), f.contract)
			f.exec(t, `INSERT INTO installments(id,decision_id,contract_id,customer_id,merchant_profile_id,installment_order,currency,principal_amount_minor,total_amount_minor,due_at,grace_period_days,collections_policy_id,collections_policy_version,collections_default_after_days,status)
SELECT $1,$2,$3,customer_id,merchant_profile_id,installment_order,currency,principal_amount_minor,total_amount_minor,due_at,grace_period_days,collections_policy_id,collections_policy_version,collections_default_after_days,status FROM installments WHERE id=$4`, installment, decision, contract, f.installment)
		}
		f.exec(t, insertPayoutQuoteSQL, contract, 3)
		entitlement, err := fc.RecordMerchantEntitlement(ctx, extcheckout.RecordMerchantEntitlementInput{SourceType: "bnpl_contract", SourceID: contract.String(), ExternalMerchantID: merchant.String(), ExternalCustomerID: externalCustomer.String(), Currency: "IRR", ReceivableAmountMinor: 100, MerchantPayableAmountMinor: 100, MerchantTransactionFeeAmountMinor: 3})
		require.NoError(t, err)
		f.exec(t, "UPDATE contracts SET financial_merchant_entitlement_id=$2 WHERE id=$1", contract, entitlement.MerchantEntitlementID)
		selected = append(selected, model.InstallmentID(installment))
	}
	return monthlyCollectionFixture{f: f, clk: &clk, fc: fc, subject: subject, merchant: merchant, externalCustomer: externalCustomer, selected: selected}
}

// Each Item represents a legitimate one-installment monthly contract in an
// isolated schema. The API maximum is 100 Items across contracts; no single
// Financing Plan exceeds the product's one-month installment limit.
func TestCollectionPerformanceItemCounts(t *testing.T) {
	for _, n := range []int{1, 3, 5, 10, 20, 50, 99, 100} {
		t.Run(fmt.Sprintf("items-%d", n), func(t *testing.T) {
			seed := seedMonthlyCollectionFixtures(t, n)
			f, clk, fc := seed.f, seed.clk, seed.fc
			ctx := f.ctx
			subject, merchant, selected := seed.subject, seed.merchant, seed.selected
			trace := &collectionPerfTrace{}
			cfg := f.pool.Config()
			cfg.ConnConfig.Tracer = trace
			pool, err := postgres.NewPool(ctx, cfg)
			require.NoError(t, err)
			defer pool.Close()
			port := &collectionPerfPort{Client: fc}
			batches, ids := repaymentbatchrp.New(), uuidgen.New()
			applier, err := repaymentbatchuc.NewDefaultPostedApplier(customerprofilerp.New(), contractrp.New(), installmentrp.New(), installmentchargerp.New(), creditaccountrp.New(), paymentattemptrp.New(), batches, ids, clk)
			require.NoError(t, err)
			uc, err := repaymentbatchuc.New(pool, batches, port, financialcommandexecutionrp.New(), customerprofilerp.New(), installmentrp.New(), contractrp.New(), creditaccountrp.New(), merchantprofilerp.New(), installmentchargerp.New(), ids, applier, clk, func(context.Context, model.CustomerID) error { return nil })
			require.NoError(t, err)
			resolver := repaymentbatchuc.NewPrincipalFinancialInstructionsResolver()
			uc.WithFinancialInstructionsResolver(resolver)
			trace.take()
			waitBefore := pool.Stat().AcquireDuration()
			start := time.Now()
			key := uuid.NewString()
			row, err := uc.CreateForCustomer(ctx, model.ExternalSubjectID(subject), selected, key)
			require.NoError(t, err)
			require.Equal(t, model.PreparedRepaymentBatchStatus, row.Status)
			require.EqualValues(t, 100*n, row.TotalAmountMinor)
			elapsed := time.Since(start)
			wait := pool.Stat().AcquireDuration() - waitBefore
			observed := trace.take()
			var txCount, locks int
			for _, q := range observed {
				upper := strings.ToUpper(strings.TrimSpace(q.SQL))
				if strings.HasPrefix(upper, "BEGIN") {
					txCount++
				}
				if strings.Contains(upper, "FOR UPDATE") || strings.Contains(upper, "FOR SHARE") {
					locks++
				}
			}
			require.EqualValues(t, 1, port.calls.Load(), "one external Prepare for one logical Collection")
			t.Logf("COLLECTION_PERF items=%d sql=%d tx=%d lock_statements=%d rpc=%d elapsed=%s pool_wait=%s", n, len(observed), txCount, locks, port.calls.Load(), elapsed, wait)
			// Explain one actual installment read request with observed bind values.
			for _, q := range observed {
				upper := strings.ToUpper(strings.TrimSpace(q.SQL))
				if strings.HasPrefix(upper, "SELECT") && strings.Contains(upper, "FROM INSTALLMENTS") {
					var plan []byte
					require.NoError(t, pool.Pool.QueryRow(ctx, "EXPLAIN (FORMAT JSON) "+q.SQL, q.Args...).Scan(&plan))
					require.NotEmpty(t, plan)
					t.Logf("COLLECTION_EXPLAIN items=%d %s", n, string(plan))
					break
				}
			}
			// Confirm the measured workload created exactly the requested claims.
			var claimed int
			require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", row.ID).Scan(&claimed))
			require.Equal(t, n, claimed)

			if n == 100 {
				// A larger selection is rejected before reading a single new
				// installment or reserving a claim/dispatching to Financial Core.
				t.Run("101-items-rejected", func(t *testing.T) {
					oversized := append(slices.Clone(selected), model.InstallmentID(uuid.New()))
					_, err := uc.CreateForCustomer(ctx, model.ExternalSubjectID(subject), oversized, uuid.NewString())
					var public *cerr.Error
					require.ErrorAs(t, err, &public)
					require.Equal(t, cerr.CodeInvalidArgument, public.Code)
					require.Equal(t, "PAYMENT_LIMIT_EXCEEDED", public.Details.Violations[0].Code)
					require.EqualValues(t, 1, port.calls.Load())
					var active int
					require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", row.ID).Scan(&active))
					require.Equal(t, 100, active)
				})
			}

			if n == 3 {
				t.Run("replay-selection", func(t *testing.T) {
					reordered := slices.Clone(selected)
					slices.Reverse(reordered)
					replay, err := uc.CreateForCustomer(ctx, model.ExternalSubjectID(subject), reordered, key)
					require.NoError(t, err)
					require.Equal(t, row.ID, replay.ID)
					require.Equal(t, row.FinancialCollectionPaymentID, replay.FinancialCollectionPaymentID)
					require.EqualValues(t, 1, port.calls.Load(), "exact reordered replay must not prepare another collection")
					_, err = uc.CreateForCustomer(ctx, model.ExternalSubjectID(subject), selected[:2], key)
					require.Error(t, err, "changed item set cannot reuse a command key")
					_, err = uc.CreateForCustomer(ctx, model.ExternalSubjectID(subject), []model.InstallmentID{selected[0], selected[0]}, uuid.NewString())
					require.Error(t, err, "duplicate item cannot produce a collection")
					_, err = uc.CreateForCustomer(ctx, model.ExternalSubjectID(subject), selected, uuid.NewString())
					require.Error(t, err, "another key cannot reserve the same debt")
					require.EqualValues(t, 1, port.calls.Load(), "rejected selections cannot reach FC")
				})
				t.Run("mixed-customer-selection", func(t *testing.T) {
					foreignCustomer, foreignSubject, foreignExternal := uuid.New(), uuid.New(), uuid.New()
					foreignAccount, foreignDecision, foreignContract, foreignInstallment := uuid.New(), uuid.New(), uuid.New(), uuid.New()
					f.exec(t, `WITH owner AS (INSERT INTO credit_owners(national_code) VALUES (lpad((floor(random()*10000000000)::bigint)::text,10,'0')) RETURNING id)
INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status) SELECT $1,$2,$3,id,'IR','active' FROM owner`, foreignCustomer, foreignSubject, foreignExternal)
					f.exec(t, `INSERT INTO credit_accounts(id,customer_id,currency,status,effective_from,credit_kind,limit_amount_minor,exposure_amount_minor) VALUES ($1,$2,'IRR','active',now(),'pay_next_month',100,100)`, foreignAccount, foreignCustomer)
					f.exec(t, `INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,decided_at,idempotency_key,idempotency_fingerprint)
SELECT $1,d.type,d.target_type,$2,d.outcome,d.reason_codes,d.policy_id,d.policy_version,d.jurisdiction,d.actor_type,d.decided_at,$3,d.idempotency_fingerprint FROM decisions d JOIN contracts c ON c.decision_id=d.id WHERE c.id=$4`, foreignDecision, foreignCustomer, uuid.NewString(), f.contract)
					f.exec(t, `INSERT INTO contracts(id,decision_id,checkout_key,customer_id,credit_account_id,merchant_profile_id,purchase_channel,credit_kind,financing_plan_version_id,financing_plan_code,agreement_id,agreement_template_id,agreement_template_version,currency,requested_amount_minor,approved_financed_amount_minor,installment_count,payable_now_amount_minor,remaining_principal_amount_minor,status,expires_at,activated_at)
SELECT $1,$2,$3,$4,$5,merchant_profile_id,purchase_channel,credit_kind,financing_plan_version_id,financing_plan_code,agreement_id,agreement_template_id,agreement_template_version,currency,requested_amount_minor,approved_financed_amount_minor,installment_count,payable_now_amount_minor,remaining_principal_amount_minor,status,expires_at,activated_at FROM contracts WHERE id=$6`, foreignContract, foreignDecision, uuid.NewString(), foreignCustomer, foreignAccount, f.contract)
					f.exec(t, `INSERT INTO installments(id,decision_id,contract_id,customer_id,merchant_profile_id,installment_order,currency,principal_amount_minor,total_amount_minor,due_at,grace_period_days,collections_policy_id,collections_policy_version,collections_default_after_days,status)
SELECT $1,$2,$3,$4,merchant_profile_id,installment_order,currency,principal_amount_minor,total_amount_minor,due_at,grace_period_days,collections_policy_id,collections_policy_version,collections_default_after_days,status FROM installments WHERE id=$5`, foreignInstallment, foreignDecision, foreignContract, foreignCustomer, f.installment)
					f.exec(t, insertPayoutQuoteSQL, foreignContract, 3)
					entitlement, err := fc.RecordMerchantEntitlement(ctx, extcheckout.RecordMerchantEntitlementInput{SourceType: "bnpl_contract", SourceID: foreignContract.String(), ExternalMerchantID: merchant.String(), ExternalCustomerID: foreignExternal.String(), Currency: "IRR", ReceivableAmountMinor: 100, MerchantPayableAmountMinor: 100, MerchantTransactionFeeAmountMinor: 3})
					require.NoError(t, err)
					f.exec(t, "UPDATE contracts SET financial_merchant_entitlement_id=$2 WHERE id=$1", foreignContract, entitlement.MerchantEntitlementID)
					before := port.calls.Load()
					_, err = uc.CreateForCustomer(ctx, model.ExternalSubjectID(subject), []model.InstallmentID{selected[0], model.InstallmentID(foreignInstallment)}, uuid.NewString())
					require.Error(t, err, "two owners cannot share a customer collection")
					require.Equal(t, before, port.calls.Load(), "mixed ownership must not reach FC")
					var foreignClaims int
					require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE installment_id=$1", foreignInstallment).Scan(&foreignClaims))
					require.Zero(t, foreignClaims)
				})
			}
			if n == 5 {
				t.Run("overlap-and-disjoint", func(t *testing.T) {
					owner := model.ExternalSubjectID(subject)
					_, err := uc.ReleaseForCustomer(ctx, owner, row.ID)
					require.NoError(t, err)
					type result struct {
						row repo.RepaymentBatchRow
						err error
					}
					race := func(a, b []model.InstallmentID) (result, result) {
						start, done := make(chan struct{}), make(chan result, 2)
						for _, selection := range [][]model.InstallmentID{a, b} {
							selection := slices.Clone(selection)
							go func() {
								<-start
								r, e := uc.CreateForCustomer(ctx, owner, selection, uuid.NewString())
								done <- result{r, e}
							}()
						}
						close(start)
						return <-done, <-done
					}
					before := port.calls.Load()
					a, b := race(selected[:2], selected[1:3])
					if a.err != nil {
						a, b = b, a
					}
					require.NoError(t, a.err)
					require.Error(t, b.err)
					require.EqualValues(t, 1, port.calls.Load()-before)
					_, err = uc.ReleaseForCustomer(ctx, owner, a.row.ID)
					require.NoError(t, err)
					before = port.calls.Load()
					c, d := race(selected[:2], selected[2:4])
					require.NoError(t, c.err)
					require.NoError(t, d.err)
					require.NotEqual(t, c.row.ID, d.row.ID)
					require.EqualValues(t, 2, port.calls.Load()-before)
					var active int
					require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE released_at IS NULL").Scan(&active))
					require.Equal(t, 4, active, "disjoint obligations may be reserved independently")
					_, err = uc.ReleaseForCustomer(ctx, owner, c.row.ID)
					require.NoError(t, err)
					_, err = uc.ReleaseForCustomer(ctx, owner, d.row.ID)
					require.NoError(t, err)
				})
			}
		})
	}
}

// Exercise independent same-day claims and the complete outstanding-debt
// invariant through the actual PostgreSQL repository and FC fake.
func TestCollectionChronologicalSameDayClaims(t *testing.T) {
	seed := seedMonthlyCollectionFixtures(t, 3)
	f, clk := seed.f, seed.clk
	ctx := f.ctx
	// The fixture creates all installments on the same day; move the third
	// schedule before any payment or claim is created.
	f.exec(t, "UPDATE installments SET due_at=due_at+interval '1 day' WHERE id=$1", seed.selected[2])
	port := &collectionPerfPort{Client: seed.fc}
	batches, ids := repaymentbatchrp.New(), uuidgen.New()
	applier, err := repaymentbatchuc.NewDefaultPostedApplier(customerprofilerp.New(), contractrp.New(), installmentrp.New(), installmentchargerp.New(), creditaccountrp.New(), paymentattemptrp.New(), batches, ids, clk)
	require.NoError(t, err)
	uc, err := repaymentbatchuc.New(f.pool, batches, port, financialcommandexecutionrp.New(), customerprofilerp.New(), installmentrp.New(), contractrp.New(), creditaccountrp.New(), merchantprofilerp.New(), installmentchargerp.New(), ids, applier, clk, func(context.Context, model.CustomerID) error { return nil })
	require.NoError(t, err)
	uc.WithFinancialInstructionsResolver(repaymentbatchuc.NewPrincipalFinancialInstructionsResolver())
	subject := model.ExternalSubjectID(seed.subject)
	_, err = uc.CreateForCustomer(ctx, subject, []model.InstallmentID{seed.selected[2]}, uuid.NewString())
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.Zero(t, port.calls.Load())
	// Neither a same-day UUID nor a pending neighbor forces an artificial
	// order. Reverse the order in which these independently keyed claims enter.
	second, err := uc.CreateForCustomer(ctx, subject, []model.InstallmentID{seed.selected[1]}, uuid.NewString())
	require.NoError(t, err)
	require.Equal(t, model.PreparedRepaymentBatchStatus, second.Status)
	first, err := uc.CreateForCustomer(ctx, subject, []model.InstallmentID{seed.selected[0]}, uuid.NewString())
	require.NoError(t, err)
	require.Equal(t, model.PreparedRepaymentBatchStatus, first.Status)
	require.NotEqual(t, first.ID, second.ID)
	_, err = uc.CreateForCustomer(ctx, subject, []model.InstallmentID{seed.selected[2]}, uuid.NewString())
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.EqualValues(t, 2, port.calls.Load())
	var count int
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE installment_id=$1 AND released_at IS NULL", seed.selected[2]).Scan(&count))
	require.Zero(t, count)

	// Bypass only the preflight with an otherwise valid durable plan. The
	// repository must independently reject the later debt under its lock.
	var plan collectionpayment.Plan
	require.NoError(t, json.Unmarshal(first.Snapshot, &plan))
	plan.ID = uuid.New()
	item := &plan.Items[0]
	item.InstallmentID = seed.selected[2]
	item.ID = collectionpayment.ItemIDForInstallment(item.InstallmentID)
	var activatedAt time.Time
	require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT c.id,c.financial_merchant_entitlement_id,c.activated_at FROM installments i JOIN contracts c ON c.id=i.contract_id WHERE i.id=$1`, item.InstallmentID).Scan(&item.ContractID, &item.MerchantEntitlementID, &activatedAt))
	component := &item.Components[0]
	component.ID = collectionpayment.PrincipalComponentID(item.InstallmentID)
	component.FinancialClaimID = item.MerchantEntitlementID.String()
	component.Assessment.SourceID = item.InstallmentID.String()
	component.Assessment.AssessedAt = activatedAt.UTC()
	allocation := &component.Allocations[0]
	allocation.ID = collectionpayment.PrincipalAllocationID(item.InstallmentID)
	allocation.EntitlementReference = item.MerchantEntitlementID.String()
	allocation.RecognitionReference = item.MerchantEntitlementID.String()
	require.NoError(t, plan.Validate())
	_, err = uc.PrepareDurably(ctx, plan, uuid.NewString())
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.ErrorContains(t, err, "repayment must include all earlier unpaid installment dates")
	require.EqualValues(t, 2, port.calls.Load())
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batches WHERE id=$1", plan.ID).Scan(&count))
	require.Zero(t, count)
}
