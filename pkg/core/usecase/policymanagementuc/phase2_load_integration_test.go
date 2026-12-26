//go:build development && integration

package policymanagementuc_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditownerrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// TestPostgreSQLPhase2CreditReadLoad is opt-in. It measures the Go repository
// path and pool latency, not checkout HTTP or financially effective writes.
func TestPostgreSQLPhase2CreditReadLoad(t *testing.T) {
	file := os.Getenv("BNPL_PHASE2_LOAD_OUTPUT")
	if file == "" {
		t.Skip("long credit workload is opt-in with BNPL_PHASE2_LOAD_OUTPUT")
	}

	f := newPolicyFixtureWithTimeout(t, 5*time.Minute)
	start := time.Now()
	members := f.seedMembers(t, 1000000)
	require.GreaterOrEqual(t, len(members), 128)
	customers := make([]model.CustomerID, 128)
	for i, owner := range members[:len(customers)] {
		customer := model.CustomerID(uuid.New())
		customers[i] = customer
		f.exec(
			t,
			`INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
        VALUES($1,$2,$3,$4,'IR','active')`,
			customer,
			uuid.New(),
			uuid.New(),
			owner,
		)
		f.exec(t, `INSERT INTO credit_accounts(customer_id,currency,credit_kind,status,effective_from,limit_amount_minor)
        SELECT $1,'IRR',kind,'active',now(),100 FROM unnest(ARRAY['pay_in_installments','pay_next_month']) kind`, customer)
	}

	ownerRepo, accounts := creditownerrp.New(), creditaccountrp.New()
	request := func(n int) error {
		idx := n % len(customers)
		return f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
			return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				state, e := ownerRepo.Tx(tx).LockCreditStateByCustomer(ctx, customers[idx])
				if e != nil {
					return e
				}

				if state.CreditOwnerID.UUID() != members[idx] || state.ScopeGeneration != 1 || state.HasOpenMembership() {
					return fmt.Errorf("incorrect owner credit period")
				}

				group, e := f.store.Tx(tx).OwnerGroup(ctx, state.CreditOwnerID)
				if e != nil {
					return e
				}

				if group != "load_test_group" {
					return fmt.Errorf("incorrect owner credit group")
				}

				rows, e := accounts.Tx(tx).ListByCustomerID(ctx, customers[idx])
				if e != nil {
					return e
				}

				if len(rows) != 2 || rows[0].ID == rows[1].ID || rows[0].CreditKind == rows[1].CreditKind ||
					rows[0].ScopeGeneration != 1 || rows[1].ScopeGeneration != 1 {
					return fmt.Errorf("incorrect account-period view")
				}

				return nil
			})
		})
	}

	type phase struct {
		TargetRPM     int     `json:"target_rpm"`
		ActualRPM     float64 `json:"actual_rpm"`
		Completed     int     `json:"completed"`
		Errors        int     `json:"errors"`
		ResponseP99MS float64 `json:"response_p99_ms"`
	}
	const workers = 32
	const duration = 30 * time.Second
	report := struct {
		SeedSeconds     float64 `json:"seed_seconds"`
		Members         int     `json:"members"`
		Profiles        int     `json:"sampled_profiles"`
		Workers         int     `json:"workers"`
		Connections     int32   `json:"connections"`
		DurationSeconds float64 `json:"duration_seconds"`
		Phases          []phase `json:"phases"`
	}{time.Since(start).Seconds(), 1000000, len(customers), workers, f.pool.Pool.Config().MaxConns, duration.Seconds(), nil}
	for _, rpm := range []int{10000, 30000} {
		type job struct {
			n  int
			at time.Time
		}
		count := rpm / 2
		p := phase{TargetRPM: rpm, Completed: count}
		jobs := make(chan job, count)
		lat := make([]time.Duration, count)
		errs := make([]error, count)
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				for j := range jobs {
					errs[j.n] = request(j.n)
					lat[j.n] = time.Since(j.at)
				}
			})
		}

		began := time.Now()
		for n := range count {
			planned := began.Add(time.Duration(n) * time.Minute / time.Duration(rpm))
			time.Sleep(time.Until(planned))
			jobs <- job{n, planned}
		}

		close(jobs)
		wg.Wait()
		p.ActualRPM = float64(count) / max(time.Since(began).Minutes(), duration.Minutes())
		for _, e := range errs {
			if e != nil {
				p.Errors++
				if p.Errors <= 3 {
					t.Logf("runtime call: %v", e)
				}
			}
		}

		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		p.ResponseP99MS = float64(lat[(99*len(lat)-1)/100]) / float64(time.Millisecond)
		t.Logf("phase=%+v", p)
		report.Phases = append(report.Phases, p)
	}

	data, e := json.MarshalIndent(report, "", "  ")
	require.NoError(t, e)
	require.NoError(t, os.WriteFile(file, data, 0600))
	for _, p := range report.Phases {
		require.Zero(t, p.Errors)
	}
}
