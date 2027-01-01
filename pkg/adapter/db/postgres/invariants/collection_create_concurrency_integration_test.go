//go:build development && integration

package invariants

import (
	"context"
	"encoding/json"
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
