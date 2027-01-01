//go:build development && integration

package invariants

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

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
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

// Simultaneous exact requests contend on the actual PostgreSQL key and
// financial execution journal. No test-only lock serializes the callers.
func TestCollectionCreateHundredSameKey(t *testing.T) {
	seed := seedMonthlyCollectionFixtures(t, 3)
	f, clk := seed.f, seed.clk
	ctx := f.ctx
	port := &collectionPerfPort{Client: seed.fc}
	batches, ids := repaymentbatchrp.New(), uuidgen.New()
	applier, err := repaymentbatchuc.NewDefaultPostedApplier(customerprofilerp.New(), contractrp.New(), installmentrp.New(), installmentchargerp.New(), creditaccountrp.New(), paymentattemptrp.New(), batches, ids, clk)
	require.NoError(t, err)
	uc, err := repaymentbatchuc.New(f.pool, batches, port, financialcommandexecutionrp.New(), customerprofilerp.New(), installmentrp.New(), contractrp.New(), creditaccountrp.New(), merchantprofilerp.New(), installmentchargerp.New(), ids, applier, clk, func(context.Context, model.CustomerID) error { return nil })
	require.NoError(t, err)
	uc.WithFinancialInstructionsResolver(repaymentbatchuc.NewPrincipalFinancialInstructionsResolver())
	key := uuid.NewString()
	subject := model.ExternalSubjectID(seed.subject)
	const count = 100
	type outcome struct {
		row repo.RepaymentBatchRow
		err error
	}
	results := make(chan outcome, count)
	ready := make(chan struct{}, count)
	begin := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ready <- struct{}{}
			<-begin
			row, err := uc.CreateForCustomer(ctx, subject, seed.selected, key, "sep", fixtureCollectionURLs())
			results <- outcome{row, err}
		}()
	}
	for i := 0; i < count; i++ {
		<-ready
	}
	close(begin)
	wg.Wait()
	close(results)
	var root uuid.UUID
	for result := range results {
		require.NoError(t, result.err)
		require.NotEqual(t, uuid.Nil, result.row.ID)
		if root == uuid.Nil {
			root = result.row.ID
		}
		require.Equal(t, root, result.row.ID)
	}
	require.EqualValues(t, 1, port.calls.Load(), "one financial Create dispatch, not just one local row")
	var roots, claims int
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batches").Scan(&roots))
	require.Equal(t, 1, roots)
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", root).Scan(&claims))
	require.Equal(t, 3, claims)

	// A provider configuration change after initial admission must not
	// retarget an existing customer key. Only the persisted command is used.
	changed := fixtureCollectionURLs()
	changed.Success = "https://changed.test/success"
	replay, err := uc.CreateForCustomer(ctx, subject, seed.selected, key, "new-provider", changed)
	require.NoError(t, err)
	require.Equal(t, root, replay.ID)
	require.EqualValues(t, 1, port.calls.Load())
	var plan collectionpayment.Plan
	require.NoError(t, json.Unmarshal(replay.Snapshot, &plan))
	command := fixtureCollectionInput(plan, key)
	command.ProviderCode = "new-provider"
	_, err = uc.CreateDurably(ctx, command)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	command = fixtureCollectionInput(plan, key)
	command.URLs = changed
	_, err = uc.CreateDurably(ctx, command)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.EqualValues(t, 1, port.calls.Load())
}

// Inject a real PostgreSQL failure in one journal row after the batch has
// advanced and applied its earlier SQL statements. The entire transaction
// must roll back; recovery applies the same authoritative posting once.
func TestCollectionPostedAtomicRollback(t *testing.T) {
	seed := seedMonthlyCollectionFixturesByMerchant(t, 3, "", true)
	f, clk := seed.f, seed.clk
	ctx := f.ctx
	port := &collectionPerfPort{Client: seed.fc}
	batches, ids := repaymentbatchrp.New(), uuidgen.New()
	applier, err := repaymentbatchuc.NewDefaultPostedApplier(customerprofilerp.New(), contractrp.New(), installmentrp.New(), installmentchargerp.New(), creditaccountrp.New(), paymentattemptrp.New(), batches, ids, clk)
	require.NoError(t, err)
	uc, err := repaymentbatchuc.New(f.pool, batches, port, financialcommandexecutionrp.New(), customerprofilerp.New(), installmentrp.New(), contractrp.New(), creditaccountrp.New(), merchantprofilerp.New(), installmentchargerp.New(), ids, applier, clk, func(context.Context, model.CustomerID) error { return nil })
	require.NoError(t, err)
	uc.WithFinancialInstructionsResolver(repaymentbatchuc.NewPrincipalFinancialInstructionsResolver())
	row, err := uc.CreateForCustomer(ctx, model.ExternalSubjectID(seed.subject), seed.selected, uuid.NewString(), "sep", fixtureCollectionURLs())
	require.NoError(t, err)
	remote, err := seed.fc.GetByID(ctx, *row.FinancialCollectionPaymentID)
	require.NoError(t, err)
	require.NoError(t, seed.fc.RecordCollectionSEPAccounting(remote.CollectionPaymentID, remote.PaymentIntentID, remote.PaymentAttemptID))
	last := append([]model.InstallmentID(nil), seed.selected...)
	slices.SortFunc(last, func(a, b model.InstallmentID) int { return strings.Compare(a.String(), b.String()) })
	f.exec(t, `CREATE FUNCTION fail_selected_collection_journal() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.reference_id=TG_ARGV[0]::uuid THEN RAISE EXCEPTION 'injected journal write failure' USING ERRCODE='40001'; END IF;
 RETURN NEW;
END $$`)
	// The UUID is generated by this isolated fixture, not supplied by a user.
	f.exec(t, fmt.Sprintf("CREATE TRIGGER fail_selected_collection_journal BEFORE INSERT ON credit_transactions FOR EACH ROW EXECUTE FUNCTION fail_selected_collection_journal('%s')", last[len(last)-1]))
	_, err = uc.Reconcile(ctx, row.ID)
	require.Error(t, err)
	var exposure uint64
	var paid, settlements, claims, journals int
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT exposure_amount_minor FROM credit_accounts WHERE id=(SELECT credit_account_id FROM contracts WHERE id=$1)", f.contract).Scan(&exposure))
	require.EqualValues(t, 300, exposure)
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM installments WHERE customer_id=$1 AND status='paid'", f.customer).Scan(&paid))
	require.Zero(t, paid)
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_settlements WHERE batch_id=$1", row.ID).Scan(&settlements))
	require.Zero(t, settlements)
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", row.ID).Scan(&claims))
	require.Equal(t, 3, claims)
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM credit_transactions WHERE reason_code='installment_paid'").Scan(&journals))
	require.Zero(t, journals)

	f.exec(t, "DROP TRIGGER fail_selected_collection_journal ON credit_transactions")
	f.exec(t, "DROP FUNCTION fail_selected_collection_journal()")
	result, err := uc.Reconcile(ctx, row.ID)
	require.NoError(t, err)
	require.True(t, result.IsAuthoritativelySettled())
	result, err = uc.Reconcile(ctx, row.ID)
	require.NoError(t, err)
	require.True(t, result.IsAuthoritativelySettled())
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT exposure_amount_minor FROM credit_accounts WHERE id=(SELECT credit_account_id FROM contracts WHERE id=$1)", f.contract).Scan(&exposure))
	require.Zero(t, exposure)
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM credit_transactions WHERE reason_code='installment_paid'").Scan(&journals))
	require.Equal(t, 3, journals)
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_settlements WHERE batch_id=$1", row.ID).Scan(&settlements))
	require.Equal(t, 1, settlements)
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", row.ID).Scan(&claims))
	require.Zero(t, claims)
}
