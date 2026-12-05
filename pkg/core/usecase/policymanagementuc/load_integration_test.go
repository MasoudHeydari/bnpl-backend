//go:build development && integration

package policymanagementuc_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Policy Maker load profile.
//
// The profile seeds policy data, then drives a mixed Runtime.Resolve workload
// against PostgreSQL at fixed arrival rates (open loop, latency measured from
// the scheduled arrival so queueing delay is not hidden) and optionally an
// unthrottled "max" phase. Results are printed as JSON and written to a file.
// See scripts/test/policy-maker-load/README.md.
//
// Environment:
//
//	COLLECTIONS_TEST_DATABASE_URL  disposable PostgreSQL (required)
//	POLICY_LOAD_FULL=1             1000 policies/family, 30s phases, max phase
//	POLICY_LOAD_POLICIES           policies per family (default 50, max 1000)
//	POLICY_LOAD_MEMBERS            credit group members to seed (default 0)
//	POLICY_LOAD_DURATION           per-phase duration, e.g. 10s (default 3s)
//	POLICY_LOAD_PHASES             comma list of requests/minute or "max"
//	                               (default "10000,30000")
//	POLICY_LOAD_WORKERS            concurrent workers (default 32)
//	POLICY_LOAD_P99_MS             optional response p99 SLO for paced phases
//	POLICY_LOAD_OUTPUT             result file (default scripts/test/policy-maker-load/results/latest.json)
const (
	loadReminderKind = iota
	loadScopedOwnerKind
	loadUnscopedOwnerKind
	loadHistoricalKind
	loadKinds
)

var loadKindNames = [loadKinds]string{
	"resolve_reminder_global_cached",
	"resolve_initial_credit_owner_scope",
	"resolve_initial_credit_unscoped_or_member_owner",
	"historical_lookup",
}

// loadKindWeights are percentages and sum to 100.
var loadKindWeights = [loadKinds]int{40, 30, 25, 5}

type loadConfig struct {
	policies int
	members  int
	workers  int
	duration time.Duration
	phases   []string
	p99SLO   time.Duration
	output   string
	full     bool
}

func envInt(t *testing.T, name string, fallback int) int {
	t.Helper()

	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}

	n, err := strconv.Atoi(strings.ReplaceAll(raw, "_", ""))
	require.NoError(t, err, name)

	return n
}

func loadConfigFromEnv(t *testing.T) loadConfig {
	t.Helper()

	cfg := loadConfig{
		policies: 50,
		duration: 3 * time.Second,
		phases:   []string{"10000", "30000"},
		workers:  32,
		output:   filepath.Join("..", "..", "..", "..", "scripts", "test", "policy-maker-load", "results", "latest.json"),
	}

	if os.Getenv("POLICY_LOAD_FULL") == "1" {
		cfg.full = true
		cfg.policies = 1000
		cfg.duration = 30 * time.Second
		cfg.phases = []string{"10000", "30000", "max"}
		cfg.workers = 64
	}

	cfg.policies = envInt(t, "POLICY_LOAD_POLICIES", cfg.policies)
	cfg.members = envInt(t, "POLICY_LOAD_MEMBERS", 0)
	cfg.workers = envInt(t, "POLICY_LOAD_WORKERS", cfg.workers)

	if raw := os.Getenv("POLICY_LOAD_DURATION"); raw != "" {
		d, err := time.ParseDuration(raw)
		require.NoError(t, err)

		cfg.duration = d
	}

	if raw := os.Getenv("POLICY_LOAD_PHASES"); raw != "" {
		cfg.phases = strings.Split(raw, ",")
	}

	if ms := envInt(t, "POLICY_LOAD_P99_MS", 0); ms > 0 {
		cfg.p99SLO = time.Duration(ms) * time.Millisecond
	}

	if raw := os.Getenv("POLICY_LOAD_OUTPUT"); raw != "" {
		cfg.output = raw
	}

	// 1000 is the per-scope runtime candidate cap; a larger seed would fail closed.
	require.True(t, cfg.policies >= 1 && cfg.policies <= 1000, "POLICY_LOAD_POLICIES must be 1..1000")
	require.True(t, cfg.members >= 0 && cfg.members <= 2_000_000, "POLICY_LOAD_MEMBERS must be 0..2000000")
	require.True(t, cfg.workers >= 1 && cfg.workers <= 512, "POLICY_LOAD_WORKERS must be 1..512")

	return cfg
}

// statementTracer counts every statement pgx sends and can capture the text of
// selected ones so they can be EXPLAINed afterwards.
type statementTracer struct {
	count   atomic.Int64
	mu      sync.Mutex
	capture func(sql string) bool
	sql     map[string]capturedStatement
}

type capturedStatement struct {
	SQL  string
	Args []any
}

func (s *statementTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	s.count.Add(1)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.capture != nil && s.capture(data.SQL) {
		s.sql["late_fee_claim"] = capturedStatement{SQL: data.SQL, Args: data.Args}
	}

	return ctx
}

func (s *statementTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func openTracedPool(f *policyFixture, t *testing.T, conns int, tracer pgx.QueryTracer) *postgres.Pool {
	t.Helper()

	cfg, err := pgxpool.ParseConfig(f.dsn)
	require.NoError(t, err)

	cfg.ConnConfig.RuntimeParams["search_path"] = f.schema
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	cfg.ConnConfig.Tracer = tracer
	cfg.MaxConns = int32(conns)
	cfg.MinConns = int32(conns)

	pool, err := postgres.NewPool(f.ctx, cfg)
	require.NoError(t, err)

	t.Cleanup(func() { _ = pool.Close() })

	return pool
}

const bumpFamilyRevisionSQL = `INSERT INTO policy_family_revisions (family,revision) VALUES ($1,1) ON CONFLICT (family) DO UPDATE SET revision=policy_family_revisions.revision+1`

// seedGlobalPolicies inserts n published policies, each with one global
// assignment (priority 1..n), in a single statement.
func (f *policyFixture) seedGlobalPolicies(t *testing.T, family, configuration string, n int) []uuid.UUID {
	t.Helper()

	definition, ok := f.registry.Family(family)
	require.True(t, ok)

	actor := uuid.New()
	now := f.clock.Now()

	rows, err := f.pool.Pool.Query(
		f.ctx,
		`WITH ids AS (SELECT g, gen_random_uuid() AS id FROM generate_series(1,$4::int) g),
p AS (INSERT INTO policies(id,family,code,name,created_by,created_at)
      SELECT id,$1,'load_'||g,'load policy',$5::uuid,$3::timestamptz FROM ids RETURNING id),
v AS (INSERT INTO policy_versions(id,policy_id,version,revision,schema_version,evaluator_version,configuration,conditions,created_by,created_at,updated_at,updated_by,published_at,published_by)
      SELECT id,id,1,2,$6::int,$7,$2::jsonb,'null'::jsonb,$5::uuid,$3::timestamptz,$3::timestamptz,$5::uuid,$3::timestamptz,$8::uuid FROM ids RETURNING id),
a AS (INSERT INTO policy_assignments(id,managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,priority,reason,source,valid_from,valid_until,created_by,created_at,updated_at)
      SELECT gen_random_uuid(),id,$1,id::text,'1','global','*',g,'load seed','policy_maker',$3::timestamptz - interval '1 hour',NULL,$5::uuid::text,$3::timestamptz,$3::timestamptz FROM ids RETURNING id)
SELECT id FROM ids ORDER BY g`,
		family,
		configuration,
		now,
		n,
		actor,
		definition.SchemaVersion,
		definition.EvaluatorVersion,
		uuid.New(),
	)
	require.NoError(t, err)

	defer rows.Close()

	var ids []uuid.UUID

	for rows.Next() {
		var id uuid.UUID

		require.NoError(t, rows.Scan(&id))

		ids = append(ids, id)
	}

	require.NoError(t, rows.Err())
	require.Len(t, ids, n)

	f.exec(t, bumpFamilyRevisionSQL, family)

	return ids
}

func (f *policyFixture) seedOwners(t *testing.T, n int) []uuid.UUID {
	t.Helper()

	// Reserve n codes after the ones already handed out by seedOwner.
	base := 1_000_000_000 + int(f.ownerSeq.Add(uint64(n))) - n

	rows, err := f.pool.Pool.Query(
		f.ctx,
		`INSERT INTO credit_owners(national_code) SELECT lpad(($1::bigint + g)::text,10,'0') FROM generate_series(1,$2::int) g RETURNING id`,
		base,
		n,
	)
	require.NoError(t, err)

	defer rows.Close()

	var ids []uuid.UUID

	for rows.Next() {
		var id uuid.UUID

		require.NoError(t, rows.Scan(&id))

		ids = append(ids, id)
	}

	require.NoError(t, rows.Err())

	return ids
}

// seedMembers adds count owners that belong to the load_test_group credit
// group (created here when absent), in batches, and returns a sample of their
// owner ids.
func (f *policyFixture) seedMembers(t *testing.T, count int) []uuid.UUID {
	t.Helper()

	const batch = 50_000

	f.exec(
		t,
		`INSERT INTO credit_groups(code,name,enabled,updated_by,updated_at) VALUES ('load_test_group','Load test group',true,'load',now()) ON CONFLICT (code) DO NOTHING`,
	)

	for done := 0; done < count; done += batch {
		n := min(batch, count-done)

		f.exec(
			t,
			`WITH o AS (INSERT INTO credit_owners(national_code) SELECT lpad((3000000000 + $1::bigint + g)::text,10,'0') FROM generate_series(1,$2::int) g RETURNING id,national_code),
e AS (INSERT INTO credit_eligibility_entries(national_code,credit_owner_id,created_by,created_at) SELECT national_code,id,'load',now() FROM o RETURNING id)
INSERT INTO credit_group_memberships(eligibility_id,version,group_code,created_by,created_at) SELECT id,1,'load_test_group','load',now() FROM e`,
			done,
			n,
		)
	}

	f.exec(t, `ANALYZE credit_owners`)
	f.exec(t, `ANALYZE credit_eligibility_entries`)
	f.exec(t, `ANALYZE credit_group_memberships`)

	rows, err := f.pool.Pool.Query(f.ctx, `SELECT credit_owner_id FROM credit_eligibility_entries WHERE created_by='load' AND hashtext(id::text) % 97 = 0 LIMIT 5000`)
	require.NoError(t, err)

	defer rows.Close()

	var sample []uuid.UUID

	for rows.Next() {
		var id uuid.UUID

		require.NoError(t, rows.Scan(&id))

		sample = append(sample, id)
	}

	require.NoError(t, rows.Err())
	require.NotEmpty(t, sample)

	return sample
}

type loadDataset struct {
	policies       int
	reminderIDs    []uuid.UUID
	scopedOwners   []uuid.UUID
	unscopedOwners []uuid.UUID
	memberOwners   []uuid.UUID
}

// seedLoadDataset creates the policy graph the workload resolves against.
// Priorities are arranged so every request has exactly one expected winner:
// global 1..N, owner scope N+1..N+3, credit_group scope N+4..N+6.
func (f *policyFixture) seedLoadDataset(t *testing.T, cfg loadConfig) loadDataset {
	t.Helper()

	n := cfg.policies
	data := loadDataset{policies: n}

	data.reminderIDs = f.seedGlobalPolicies(t, reminderv1.FamilyCode, reminderConfig, n)
	f.seedGlobalPolicies(t, initialcreditlimit.FamilyCode, creditConfig, n)

	policyID, versionID := f.newPublished(t, initialcreditlimit.FamilyCode, creditAltCfg)

	data.scopedOwners = f.seedOwners(t, min(200, max(10, n)))
	data.unscopedOwners = f.seedOwners(t, 100)

	f.exec(
		t,
		`INSERT INTO policy_assignments(id,managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,priority,reason,source,valid_from,valid_until,created_by,created_at,updated_at)
 SELECT gen_random_uuid(),$1,$2,$3,'1','credit_owner',o::text,$4::int + p,'load seed','policy_maker',$5,NULL,'load',$5,$5
 FROM unnest($6::uuid[]) o CROSS JOIN generate_series(1,3) p`,
		versionID,
		initialcreditlimit.FamilyCode,
		policyID.String(),
		n,
		f.clock.Now().Add(-time.Hour),
		data.scopedOwners,
	)
	f.exec(
		t,
		`INSERT INTO policy_assignments(id,managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,priority,reason,source,valid_from,valid_until,created_by,created_at,updated_at)
 SELECT gen_random_uuid(),$1,$2,$3,'1','credit_group','load_test_group',$4::int + 3 + p,'load seed','policy_maker',$5,NULL,'load',$5,$5
 FROM generate_series(1,3) p`,
		versionID,
		initialcreditlimit.FamilyCode,
		policyID.String(),
		n,
		f.clock.Now().Add(-time.Hour),
	)
	f.exec(t, bumpFamilyRevisionSQL, initialcreditlimit.FamilyCode)

	if cfg.members > 0 {
		data.memberOwners = f.seedMembers(t, cfg.members)
	}

	for _, table := range []string{"policies", "policy_versions", "policy_assignments"} {
		f.exec(t, "ANALYZE "+table)
	}

	return data
}

// loadRequest executes one weighted-random Runtime call inside its own
// transaction, mirroring how a business transaction would call it.
func (f *policyFixture) loadRequest(ctx context.Context, pool *postgres.Pool, data loadDataset, rng *rand.Rand) (int, error) {
	roll := rng.IntN(100)
	kind := loadHistoricalKind
	threshold := 0

	for k := range loadKinds {
		threshold += loadKindWeights[k]
		if roll < threshold {
			kind = k

			break
		}
	}

	n := data.policies

	switch kind {
	case loadReminderKind:
		return kind, pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				selected, err := f.runtime.Resolve(ctx, tx, reminderv1.FamilyCode, nil)
				if err != nil {
					return err
				}

				if selected.Priority != n {
					return fmt.Errorf("reminder priority %d, want %d", selected.Priority, n)
				}

				return nil
			})
		})

	case loadScopedOwnerKind:
		owner := data.scopedOwners[rng.IntN(len(data.scopedOwners))]

		return kind, f.resolveInitialCredit(ctx, pool, owner, len(data.memberOwners) > 0, n+3)

	case loadUnscopedOwnerKind:
		if len(data.memberOwners) > 0 {
			owner := data.memberOwners[rng.IntN(len(data.memberOwners))]

			return kind, f.resolveInitialCredit(ctx, pool, owner, true, n+6)
		}

		owner := data.unscopedOwners[rng.IntN(len(data.unscopedOwners))]

		return kind, f.resolveInitialCredit(ctx, pool, owner, false, n)

	default:
		id := data.reminderIDs[rng.IntN(len(data.reminderIDs))]
		ref := policy.Ref{ID: id.String(), Version: "1"}

		return kind, pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			_, err := f.runtime.Historical(ctx, conn, reminderv1.FamilyCode, ref)

			return err
		})
	}
}

func (f *policyFixture) resolveInitialCredit(ctx context.Context, pool *postgres.Pool, owner uuid.UUID, withMembership bool, wantPriority int) error {
	ownerID, err := model.ParseCreditOwnerID(owner.String())
	if err != nil {
		return err
	}

	return pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var scopes []dynamicpolicy.Scope

			if withMembership {
				if e := f.runtime.FenceMembership(ctx, tx); e != nil {
					return e
				}

				resolved, e := f.runtime.OwnerScopes(ctx, tx, ownerID)
				if e != nil {
					return e
				}

				scopes = resolved
			} else {
				scopes = []dynamicpolicy.Scope{ownerScope(owner)}
			}

			selected, e := f.runtime.Resolve(ctx, tx, initialcreditlimit.FamilyCode, nil, scopes...)
			if e != nil {
				return e
			}

			if selected.Priority != wantPriority {
				return fmt.Errorf("initial credit priority %d, want %d", selected.Priority, wantPriority)
			}

			return nil
		})
	})
}

type latencyStats struct {
	P50Ms float64 `json:"p50_ms"`
	P95Ms float64 `json:"p95_ms"`
	P99Ms float64 `json:"p99_ms"`
	MaxMs float64 `json:"max_ms"`
}

func summarize(samples []int64) latencyStats {
	if len(samples) == 0 {
		return latencyStats{}
	}

	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })

	at := func(q float64) float64 {
		idx := min(len(samples)-1, int(q*float64(len(samples))))

		return float64(samples[idx]) / 1e6
	}

	return latencyStats{P50Ms: at(0.50), P95Ms: at(0.95), P99Ms: at(0.99), MaxMs: float64(samples[len(samples)-1]) / 1e6}
}

type phaseResult struct {
	Name                string            `json:"name"`
	TargetRPM           int               `json:"target_requests_per_minute"`
	TargetRPS           float64           `json:"target_requests_per_second"`
	DurationSeconds     float64           `json:"duration_seconds"`
	Completed           int               `json:"completed"`
	Errors              int               `json:"errors"`
	FirstErrors         []string          `json:"first_errors,omitempty"`
	AchievedRPS         float64           `json:"achieved_requests_per_second"`
	AchievedRPM         float64           `json:"achieved_requests_per_minute"`
	Response            latencyStats      `json:"response_latency_from_scheduled_arrival"`
	Service             latencyStats      `json:"service_latency"`
	Statements          int64             `json:"sql_statements"`
	StatementsPerReq    float64           `json:"sql_statements_per_request"`
	RequestsByKind      map[string]int    `json:"requests_by_kind"`
	TargetMet           bool              `json:"target_met"`
	TargetMetDefinition string            `json:"target_met_definition"`
	Extra               map[string]string `json:"notes,omitempty"`
}

func (f *policyFixture) runPhase(t *testing.T, cfg loadConfig, data loadDataset, pool *postgres.Pool, tracer *statementTracer, spec string) phaseResult {
	t.Helper()

	var (
		rpm     int
		maxMode = spec == "max"
	)

	if !maxMode {
		rpm = envPhaseRPM(t, spec)
	}

	type workerOut struct {
		response, service []int64
		errors            int
		firstErrors       []string
		kinds             [loadKinds]int
	}

	var (
		outs     = make([]workerOut, cfg.workers)
		arrivals = make(chan time.Time, cfg.workers*8)
		wg       sync.WaitGroup
		before   = tracer.count.Load()
		start    = time.Now()
		deadline = start.Add(cfg.duration)
	)

	for w := range cfg.workers {
		wg.Add(1)

		go func() {
			defer wg.Done()

			rng := rand.New(rand.NewPCG(uint64(w)+1, uint64(start.UnixNano())))
			out := &outs[w]

			do := func(scheduled time.Time) {
				began := time.Now()
				kind, err := f.loadRequest(f.ctx, pool, data, rng)
				ended := time.Now()

				out.kinds[kind]++
				out.service = append(out.service, ended.Sub(began).Nanoseconds())
				out.response = append(out.response, ended.Sub(scheduled).Nanoseconds())

				if err != nil {
					out.errors++

					if len(out.firstErrors) < 3 {
						out.firstErrors = append(out.firstErrors, err.Error())
					}
				}
			}

			if maxMode {
				for time.Now().Before(deadline) {
					do(time.Now())
				}

				return
			}

			for scheduled := range arrivals {
				do(scheduled)
			}
		}()
	}

	if !maxMode {
		interval := time.Duration(float64(time.Minute) / float64(rpm))

		for i := 0; ; i++ {
			scheduled := start.Add(time.Duration(i) * interval)
			if !scheduled.Before(deadline) {
				break
			}

			if wait := time.Until(scheduled); wait > 0 {
				time.Sleep(wait)
			}

			arrivals <- scheduled
		}

		close(arrivals)
	}

	wg.Wait()

	elapsed := time.Since(start)
	result := phaseResult{
		Name:                spec,
		TargetRPM:           rpm,
		TargetRPS:           float64(rpm) / 60,
		DurationSeconds:     elapsed.Seconds(),
		RequestsByKind:      map[string]int{},
		TargetMetDefinition: "achieved >= 98% of target with zero errors; max phase has no target and is always true when error-free",
	}

	var response, service []int64

	for _, out := range outs {
		response = append(response, out.response...)
		service = append(service, out.service...)
		result.Errors += out.errors

		for _, e := range out.firstErrors {
			if len(result.FirstErrors) < 5 {
				result.FirstErrors = append(result.FirstErrors, e)
			}
		}

		for k := range loadKinds {
			result.RequestsByKind[loadKindNames[k]] += out.kinds[k]
		}
	}

	result.Completed = len(response)
	result.AchievedRPS = float64(result.Completed) / elapsed.Seconds()
	result.AchievedRPM = result.AchievedRPS * 60
	result.Response = summarize(response)
	result.Service = summarize(service)
	result.Statements = tracer.count.Load() - before

	if result.Completed > 0 {
		result.StatementsPerReq = float64(result.Statements) / float64(result.Completed)
	}

	result.TargetMet = result.Errors == 0 && (maxMode || result.AchievedRPS >= 0.98*result.TargetRPS)

	return result
}

func envPhaseRPM(t *testing.T, spec string) int {
	t.Helper()

	rpm, err := strconv.Atoi(strings.TrimSpace(strings.ReplaceAll(spec, "_", "")))
	require.NoError(t, err, "phase %q must be requests/minute or max", spec)
	require.Positive(t, rpm)

	return rpm
}

type loadReport struct {
	GeneratedAt time.Time         `json:"generated_at"`
	Environment map[string]string `json:"environment"`
	Config      map[string]any    `json:"config"`
	Mix         map[string]int    `json:"workload_mix_percent"`
	Phases      []phaseResult     `json:"phases"`
	Explain     map[string]string `json:"explain_analyze_buffers"`
}

func (f *policyFixture) environment(t *testing.T) map[string]string {
	t.Helper()

	env := map[string]string{
		"go":         runtime.Version(),
		"goos_arch":  runtime.GOOS + "/" + runtime.GOARCH,
		"gomaxprocs": strconv.Itoa(runtime.GOMAXPROCS(0)),
		"num_cpu":    strconv.Itoa(runtime.NumCPU()),
		"note":       "load generator and PostgreSQL share this host unless COLLECTIONS_TEST_DATABASE_URL points elsewhere",
	}

	if raw, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "model name") {
				env["cpu_model"] = strings.TrimSpace(line[strings.Index(line, ":")+1:])

				break
			}
		}
	}

	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "MemTotal:") {
				env["mem_total"] = strings.TrimSpace(strings.TrimPrefix(line, "MemTotal:"))

				break
			}
		}
	}

	var version, maxConns, sharedBuffers string

	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT version()").Scan(&version))
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SHOW max_connections").Scan(&maxConns))
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SHOW shared_buffers").Scan(&sharedBuffers))

	env["postgres_version"] = version
	env["postgres_max_connections"] = maxConns
	env["postgres_shared_buffers"] = sharedBuffers

	return env
}

// explainAnalyze runs EXPLAIN (ANALYZE, BUFFERS) inside a rolled-back
// transaction so locking statements leave no trace.
func (f *policyFixture) explainAnalyze(t *testing.T, sql string, args ...any) string {
	t.Helper()

	tx, err := f.pool.Pool.Begin(f.ctx)
	require.NoError(t, err)

	defer func() { _ = tx.Rollback(f.ctx) }()

	rows, err := tx.Query(f.ctx, "EXPLAIN (ANALYZE, BUFFERS) "+sql, args...)
	require.NoError(t, err)

	defer rows.Close()

	var plan strings.Builder

	for rows.Next() {
		var line string

		require.NoError(t, rows.Scan(&line))

		plan.WriteString(line)
		plan.WriteByte('\n')
	}

	require.NoError(t, rows.Err())

	return plan.String()
}

// runtimeCandidatesSQL mirrors managedpolicyrp.RuntimeCandidates exactly; the
// repository keeps it as an unexported constant.
const runtimeCandidatesSQL = `SELECT a.id,a.managed_version_id,a.policy_family,a.policy_id,a.policy_version,a.subject_type,a.subject_id,a.priority,a.reason,a.valid_from,a.valid_until,a.created_by,a.created_at,a.updated_at,v.schema_version,v.evaluator_version,v.configuration,v.conditions
 FROM policy_assignments a JOIN policy_versions v ON v.id=a.managed_version_id JOIN policies p ON p.id=v.policy_id
 WHERE a.policy_family=$1 AND a.subject_type=$2 AND a.subject_id=$3 AND (a.valid_until IS NULL OR (a.valid_until>$4 AND a.valid_until>a.valid_from)) AND v.published_at IS NOT NULL AND p.family=a.policy_family ORDER BY a.priority DESC,a.id LIMIT 1001`

const ownerGroupSQL = `SELECT COALESCE((SELECT g.code FROM credit_eligibility_entries e JOIN LATERAL (SELECT group_code FROM credit_group_memberships WHERE eligibility_id=e.id ORDER BY version DESC LIMIT 1) m ON true JOIN credit_groups g ON g.code=m.group_code AND g.enabled WHERE e.credit_owner_id=$1),'') AS code`

func (f *policyFixture) explainAll(t *testing.T, data loadDataset, tracer *statementTracer, pool *postgres.Pool) map[string]string {
	t.Helper()

	now := f.clock.Now()
	plans := map[string]string{
		"runtime_candidates_global_reminder":       f.explainAnalyze(t, runtimeCandidatesSQL, reminderv1.FamilyCode, "global", "*", now),
		"runtime_candidates_global_initial":        f.explainAnalyze(t, runtimeCandidatesSQL, initialcreditlimit.FamilyCode, "global", "*", now),
		"runtime_candidates_owner_scope":           f.explainAnalyze(t, runtimeCandidatesSQL, initialcreditlimit.FamilyCode, "credit_owner", data.scopedOwners[0].String(), now),
		"runtime_candidates_credit_group_scope":    f.explainAnalyze(t, runtimeCandidatesSQL, initialcreditlimit.FamilyCode, "credit_group", "load_test_group", now),
		"runtime_revision":                         f.explainAnalyze(t, `SELECT COALESCE((SELECT revision FROM policy_family_revisions WHERE family=$1),0) AS revision`, reminderv1.FamilyCode),
		"historical_published_version_lookup":      f.explainAnalyze(t, `SELECT id FROM policy_versions WHERE policy_id=$1 AND version=$2 AND published_at IS NOT NULL AND EXISTS (SELECT 1 FROM policies WHERE id=$1 AND family=$3)`, data.reminderIDs[0], 1, reminderv1.FamilyCode),
		"command_receipt_editor_lookup_publish":    f.explainAnalyze(t, `SELECT EXISTS(SELECT 1 FROM policy_command_receipts WHERE operation='edit_draft' AND target_id=$1 AND actor_id=$2) AS exists`, uuid.New(), uuid.New()),
		"priority_conflict_check_activate_reorder": f.explainAnalyze(t, `SELECT EXISTS (SELECT 1 FROM policy_assignments WHERE managed_version_id IS NOT NULL AND policy_family=$1 AND subject_type=$2 AND subject_id=$3 AND priority=$4 AND tstzrange(valid_from,valid_until,'[)') && tstzrange($5,$6,'[)')) AS exists`, reminderv1.FamilyCode, "global", "*", 1, now, nil),
	}

	if len(data.memberOwners) > 0 {
		plans["owner_group_membership_lookup"] = f.explainAnalyze(t, ownerGroupSQL, data.memberOwners[0])
	}

	// Late-fee claim: the repository keeps the SQL inside the function, so run
	// it once through the tracer and replay the exact statement with EXPLAIN.
	// It reads installments, which this profile does not seed, so the plan
	// shows the policy_versions anti-join shape on an empty installments table.
	tracer.mu.Lock()
	tracer.capture = func(sql string) bool {
		return strings.Contains(sql, "FOR UPDATE SKIP LOCKED") && strings.Contains(sql, "FROM installments")
	}
	tracer.sql = map[string]capturedStatement{}
	tracer.mu.Unlock()

	err := pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			installmentQ := installmentrp.New().Tx(tx)
			_, e := installmentQ.ClaimOverdueForLateFee(ctx, now, 100)

			return e
		})
	})
	require.NoError(t, err)

	tracer.mu.Lock()
	captured, ok := tracer.sql["late_fee_claim"]
	tracer.capture = nil
	tracer.mu.Unlock()

	if ok {
		plans["late_fee_claim_empty_installments"] = f.explainAnalyze(t, captured.SQL, captured.Args...)
	} else {
		plans["late_fee_claim_empty_installments"] = "statement not captured"
	}

	return plans
}

func TestPostgreSQLPolicyMaker_LoadProfile(t *testing.T) {
	cfg := loadConfigFromEnv(t)
	seedBudget := 10 * time.Minute

	if cfg.members > 100_000 {
		seedBudget = 45 * time.Minute
	}

	f := newPolicyFixtureWithTimeout(t, seedBudget+time.Duration(len(cfg.phases)+2)*cfg.duration+5*time.Minute)

	seedStarted := time.Now()
	data := f.seedLoadDataset(t, cfg)
	seedElapsed := time.Since(seedStarted)

	tracer := &statementTracer{sql: map[string]capturedStatement{}}
	loadPool := openTracedPool(f, t, min(cfg.workers, 48), tracer)

	// Warm the connection pool and the compiled global snapshots so phases
	// measure steady state, not first-use compilation.
	rng := rand.New(rand.NewPCG(1, 2))

	for range 200 {
		_, err := f.loadRequest(f.ctx, loadPool, data, rng)
		require.NoError(t, err)
	}

	report := loadReport{
		GeneratedAt: time.Now().UTC(),
		Environment: f.environment(t),
		Mix:         map[string]int{},
		Config: map[string]any{
			"policies_per_family":  cfg.policies,
			"credit_group_members": cfg.members,
			"workers":              cfg.workers,
			"pool_connections":     min(cfg.workers, 48),
			"phase_duration":       cfg.duration.String(),
			"phases":               cfg.phases,
			"full_profile":         cfg.full,
			"seed_seconds":         seedElapsed.Seconds(),
			"clock":                "fixed business instant; open-loop arrivals",
		},
	}

	for k := range loadKinds {
		report.Mix[loadKindNames[k]] = loadKindWeights[k]
	}

	for _, spec := range cfg.phases {
		phase := f.runPhase(t, cfg, data, loadPool, tracer, strings.TrimSpace(spec))
		report.Phases = append(report.Phases, phase)

		t.Logf(
			"phase=%s target_rpm=%d achieved_rpm=%.0f completed=%d errors=%d response p50=%.2fms p95=%.2fms p99=%.2fms service p99=%.2fms statements/req=%.2f",
			phase.Name,
			phase.TargetRPM,
			phase.AchievedRPM,
			phase.Completed,
			phase.Errors,
			phase.Response.P50Ms,
			phase.Response.P95Ms,
			phase.Response.P99Ms,
			phase.Service.P99Ms,
			phase.StatementsPerReq,
		)

		require.Zero(t, phase.Errors, "phase %s: %v", phase.Name, phase.FirstErrors)

		if cfg.p99SLO > 0 && phase.Name != "max" {
			require.LessOrEqual(t, phase.Response.P99Ms, float64(cfg.p99SLO)/1e6, "phase %s p99 exceeds POLICY_LOAD_P99_MS", phase.Name)
		}
	}

	report.Explain = f.explainAll(t, data, tracer, loadPool)

	raw, err := json.MarshalIndent(report, "", "  ")
	require.NoError(t, err)

	require.NoError(t, os.MkdirAll(filepath.Dir(cfg.output), 0o755))
	require.NoError(t, os.WriteFile(cfg.output, raw, 0o644))

	var plans strings.Builder

	names := make([]string, 0, len(report.Explain))
	for name := range report.Explain {
		names = append(names, name)
	}

	sort.Strings(names)

	for _, name := range names {
		fmt.Fprintf(&plans, "-- %s\n%s\n", name, report.Explain[name])
	}

	require.NoError(t, os.WriteFile(strings.TrimSuffix(cfg.output, filepath.Ext(cfg.output))+".explain.txt", []byte(plans.String()), 0o644))

	// Plans are long; stdout carries the summary and the file carries the plans.
	summary := report
	summary.Explain = map[string]string{"see": strings.TrimSuffix(cfg.output, filepath.Ext(cfg.output)) + ".explain.txt"}

	printed, err := json.MarshalIndent(summary, "", "  ")
	require.NoError(t, err)

	fmt.Println(string(printed))
}
