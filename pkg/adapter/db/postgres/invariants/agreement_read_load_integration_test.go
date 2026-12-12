//go:build development && integration

package invariants

import (
	"context"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
)

// TestPhase3EffectiveAgreementReadLoad measures one indexed repository read.
// It is not HTTP, origination throughput, or a production capacity estimate.
func TestPhase3EffectiveAgreementReadLoad(t *testing.T) {
	if os.Getenv("BNPL_PHASE3_AGREEMENT_LOAD") != "1" {
		t.Skip("the independent agreement read workload is opt-in")
	}

	const sampleSize = 64
	const workers = 24
	const duration = 10 * time.Second

	f := newFixture(t, true)
	merchants := make([]model.MerchantProfileID, sampleSize)
	agreements := make([]model.AgreementID, sampleSize)
	for i := range merchants {
		merchant, agreement := uuid.New(), uuid.New()
		f.exec(t,
			`INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction)
                VALUES($1,$2,'Load fixture','active','low',12,'IR')`,
			merchant,
			uuid.New(),
		)
		f.exec(t, agreementfixture.InsertMerchantAgreementSQL, merchant, agreement)
		merchants[i], agreements[i] = model.MerchantProfileID(merchant), model.AgreementID(agreement)
	}

	t.Logf(
		"workload=effective agreement lookup merchants=%d workers=%d pool_max=%d duration=%s",
		sampleSize,
		workers,
		f.pool.Pool.Config().MaxConns,
		duration,
	)
	at := time.Now().UTC().Add(time.Second)
	store := agreementrp.New()
	for _, rpm := range []int{10_000, 30_000} {
		period := time.Minute / time.Duration(rpm)
		count := int(duration / period)
		type request struct {
			index int
			due   time.Time
		}

		queue := make(chan request, count)
		durations := make([]time.Duration, count)
		var faults atomic.Int64
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				for req := range queue {
					i := req.index % sampleSize
					var got model.Agreement
					err := f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
						q := store.Conn(conn)
						var err error
						got, err = q.FindEffectiveForMerchant(ctx, merchants[i], model.MerchantCooperationAgreementType, at)
						return err
					})
					if err != nil || got.ID != agreements[i] {
						faults.Add(1)
					}

					durations[req.index] = time.Since(req.due)
				}
			})
		}

		start := time.Now()
		for i := range count {
			due := start.Add(time.Duration(i) * period)
			if pause := time.Until(due); pause > 0 {
				time.Sleep(pause)
			}

			queue <- request{index: i, due: due}
		}

		close(queue)
		wg.Wait()
		elapsed := max(time.Since(start), duration)
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[(len(durations)*99+99)/100-1]
		t.Logf(
			"target_rpm=%d actual_rpm=%.2f completed=%d errors=%d p99=%s",
			rpm,
			float64(count)/elapsed.Minutes(),
			count,
			faults.Load(),
			p99,
		)
		require.Zero(t, faults.Load())
	}
}
