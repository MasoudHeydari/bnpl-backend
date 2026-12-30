//go:build development && integration

package invariants

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Seed only the valid-shaped scheduling prerequisites. The external
// recognition IDs in this isolated fixture are synthetic; the test verifies
// repository claim/rollback/fencing, not a real financial receipt or effect.
// Financial effects and exposure are exercised by the actual checkout E2E.
func seedCancellationQueue(t *testing.T, f *fixture, count int, now time.Time) {
	t.Helper()

	outlet, terminal := uuid.New(), uuid.New()
	f.exec(t, `INSERT INTO merchant_outlets(id,merchant_profile_id,external_merchant_id,external_outlet_id,status,presences,jurisdiction)
SELECT $1,m.id,m.external_merchant_id,$2,'active','["PHYSICAL"]','IR'
FROM merchant_profiles m JOIN contracts c ON c.merchant_profile_id=m.id WHERE c.id=$3`, outlet, uuid.New(), f.contract)
	f.exec(t, `INSERT INTO merchant_terminals(id,merchant_outlet_id,external_merchant_id,terminal_id,channel,status)
SELECT $1,id,external_merchant_id,910001,'online','active' FROM merchant_outlets WHERE id=$2`, terminal, outlet)
	f.exec(t, `WITH source AS (
SELECT * FROM contracts WHERE id=$1
), ds AS (
 INSERT INTO decisions(id,type,target_type,target_id,outcome,policy_id,policy_version,jurisdiction,actor_type,expires_at,decided_at)
 SELECT gen_random_uuid(),'contract_approval','checkout_key',gen_random_uuid(),'approved',
 'checkout_contract_approval','v2','IR','system',$4::timestamptz,$4::timestamptz-interval '40 minutes'
 FROM generate_series(1,$2)
 RETURNING id
)
INSERT INTO contracts(id,decision_id,checkout_key,customer_id,credit_account_id,merchant_profile_id,merchant_outlet_id,
 purchase_channel,credit_kind,financing_plan_version_id,financing_plan_code,agreement_id,agreement_template_id,
 agreement_template_version,currency,requested_amount_minor,approved_financed_amount_minor,installment_count,
 payable_now_amount_minor,remaining_principal_amount_minor,status,expires_at,activated_at,created_at,updated_at)
SELECT gen_random_uuid(),ds.id,ds.id::text,s.customer_id,s.credit_account_id,s.merchant_profile_id,$3,
 'online',s.credit_kind,s.financing_plan_version_id,s.financing_plan_code,s.agreement_id,s.agreement_template_id,
 s.agreement_template_version,'IRR',100,100,2,0,100,'active',$4::timestamptz,$4::timestamptz-interval '40 minutes',$4::timestamptz-interval '40 minutes',$4::timestamptz-interval '40 minutes'
FROM ds CROSS JOIN source s`, f.contract, count, outlet, now)
	// Reuse the real schema's recognized-contract prerequisites (the same
	// frozen quote shape used by the existing settlement invariant fixtures).
	f.exec(t, `INSERT INTO merchant_commission_quotes(
 contract_id,merchant_profile_id,purchase_channel,financing_plan_code,gross_purchase_amount_minor,
 commission_rate_bps,commission_amount_minor,used_default_rate,currency,commission_policy_id,
 commission_policy_version,settlement_policy_id,settlement_policy_version,selection_evidence,relative_schedule)
SELECT id,merchant_profile_id,purchase_channel,financing_plan_code,100,300,3,false,'IRR',
 'queue-commission','v1','queue-settlement','v1',
 '[{"family":"merchant_commission","selection_timestamp":"2026-01-01T00:00:00Z","denied":false,"selected":[{"assignment_id":"fixture-commission","policy_id":"queue-commission","policy_configuration_version":"v1"}]},{"family":"merchant_settlement","selection_timestamp":"2026-01-01T00:00:00Z","denied":false,"selected":[{"assignment_id":"fixture-settlement","policy_id":"queue-settlement","policy_configuration_version":"v1"}]}]',
 '[{"month_offset":1,"day_of_month":10,"share_bps":10000}]'
FROM contracts WHERE merchant_outlet_id=$1`, outlet)
	f.exec(t, `UPDATE contracts SET financial_merchant_entitlement_id=gen_random_uuid() WHERE merchant_outlet_id=$1`, outlet)
	f.exec(t, `INSERT INTO checkout_sessions(id,public_token,origin,merchant_profile_id,merchant_outlet_id,
 customer_id,purchase_channel,merchant_terminal_id,idempotency_key,merchant_order_id,
 return_destination,return_url,requested_amount_minor,currency,status,expires_at,
 selected_credit_kind,decision_id,contract_id,verification_pending_at,verification_deadline_at,
 verification_policy_version,cancellation_pending_at,created_at,updated_at)
SELECT gen_random_uuid(),'cs_'||md5(c.id::text)||md5(c.decision_id::text),'external_partner',c.merchant_profile_id,$1,
 c.customer_id,'online',$2,c.id::text,c.id::text,'queue','https://queue.test/return',100,'IRR','cancellation_pending',$3::timestamptz,
 c.credit_kind,c.decision_id,c.id,$3::timestamptz-interval '40 minutes',$3::timestamptz-interval '10 minutes','queue-fixture',
 $3::timestamptz-interval '5 minutes'+row_number() OVER (ORDER BY c.id)*interval '1 millisecond',
 $3::timestamptz-interval '40 minutes',$3::timestamptz-interval '5 minutes'
FROM contracts c WHERE c.merchant_outlet_id=$1`, outlet, terminal, now)
}

func TestPostgreSQLCancellationQueueFairClaimsAndRestart(t *testing.T) {
	f := newFixture(t, true)
	now := time.Now().UTC().Truncate(time.Microsecond)
	const total = 1000
	seedCancellationQueue(t, f, total, now)
	r := checkoutsessionrp.New()
	localClaimUntil := now.Add(2 * time.Minute)
	claim := func(at, until time.Time, size int) []repo.PendingFinancingCancellationClaim {
		t.Helper()
		var rows []repo.PendingFinancingCancellationClaim
		err := f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := r.Tx(tx)
				var err error
				rows, err = q.ClaimPendingFinancingCancellations(ctx, at, until, size)
				return err
			})
		})
		require.NoError(t, err)
		return rows
	}

	// The real claim transaction is independent of the later processing.
	// Simulate 100 damaged rows by never recording a successful processing
	// outcome after reserving them, including a scheduler stop/restart.
	claimed := make(map[model.CheckoutSessionID]int64, total)
	for _, size := range []int{1, 2, 97} {
		rows := claim(now, localClaimUntil, size)
		require.Len(t, rows, size)
		for _, row := range rows {
			require.NotContains(t, claimed, row.SessionID)
			require.EqualValues(t, 1, row.Generation)
			claimed[row.SessionID] = row.Generation
		}
	}
	require.Len(t, claimed, 100)

	// A transaction lost before commit does not reserve any rows.
	fail := errors.New("local claim transaction failed")
	var rolledBack []repo.PendingFinancingCancellationClaim
	err := f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := r.Tx(tx)
			var err error
			rolledBack, err = q.ClaimPendingFinancingCancellations(ctx, now, localClaimUntil, 100)
			if err != nil {
				return err
			}

			return fail
		})
	})
	require.ErrorIs(t, err, fail)
	require.Len(t, rolledBack, 100)
	rows := claim(now, localClaimUntil, 100)
	require.ElementsMatch(t, rolledBack, rows)
	remember := func(rows []repo.PendingFinancingCancellationClaim) {
		t.Helper()
		for _, row := range rows {
			require.NotContains(t, claimed, row.SessionID)
			require.EqualValues(t, 1, row.Generation)
			claimed[row.SessionID] = row.Generation
		}
	}
	remember(rows)

	// Hold the first worker's real row locks. The independent second
	// transaction must claim different rows rather than block or duplicate.
	firstLocked := make(chan []repo.PendingFinancingCancellationClaim, 1)
	releaseFirst := make(chan struct{})
	firstErr := make(chan error, 1)
	go func() {
		firstErr <- f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := r.Tx(tx)
				rows, err := q.ClaimPendingFinancingCancellations(ctx, now, localClaimUntil, 100)
				if err != nil {
					return err
				}

				firstLocked <- rows
				select {
				case <-releaseFirst:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		})
	}()
	defer func() {
		select {
		case <-releaseFirst:
		default:
			close(releaseFirst)
		}
	}()
	var locked []repo.PendingFinancingCancellationClaim
	select {
	case locked = <-firstLocked:
	case err := <-firstErr:
		require.NoError(t, fmt.Errorf("first worker terminated before barrier: %w", err))
	case <-f.ctx.Done():
		require.NoError(t, f.ctx.Err())
	}
	require.Len(t, locked, 100)
	other := claim(now, localClaimUntil, 100)
	require.Len(t, other, 100)
	close(releaseFirst)
	require.NoError(t, <-firstErr)
	remember(locked)
	remember(other)
	for len(claimed) < total {
		rows := claim(now, localClaimUntil, 100)
		require.NotEmpty(t, rows)
		remember(rows)
	}

	require.Len(t, claimed, total, "all 900 other rows progress without a successful touch for the first 100")
	require.Empty(t, claim(now, localClaimUntil, 100))

	// A new process/worker reclaims expired local work on its original
	// identity. An old generation cannot overwrite the new schedule.
	retryNow := localClaimUntil.Add(time.Second)
	retryUntil := retryNow.Add(2 * time.Minute)
	reclaimed := claim(retryNow, retryUntil, 1)
	require.Len(t, reclaimed, 1)
	// Once all rows share the same persisted due time, their session IDs
	// (not their original pending order) break ties deterministically.
	previousGeneration, known := claimed[reclaimed[0].SessionID]
	require.True(t, known)
	require.EqualValues(t, 1, previousGeneration)
	require.EqualValues(t, 2, reclaimed[0].Generation)
	oldest := repo.PendingFinancingCancellationClaim{
		SessionID: reclaimed[0].SessionID, Generation: previousGeneration,
	}
	err = f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := r.Tx(tx)
			return q.SchedulePendingFinancingCancellation(ctx, oldest, retryNow.Add(time.Hour), "integrity_review")
		})
	})
	require.NoError(t, err)
	var storedTime time.Time
	var storedGeneration int64
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT cancellation_retry_at,cancellation_retry_generation FROM checkout_sessions WHERE id=$1", oldest.SessionID).Scan(&storedTime, &storedGeneration))
	require.Equal(t, retryUntil, storedTime.UTC())
	require.EqualValues(t, 2, storedGeneration)
}
