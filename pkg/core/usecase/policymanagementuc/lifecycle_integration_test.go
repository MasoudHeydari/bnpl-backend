//go:build development && integration

package policymanagementuc_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/managedpolicyrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	merchantprovisioningv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

const (
	reminderConfig = `{"pre_due_hour":9,"due_today_hour":10,"grace_hour":11}`
	reminderAltCfg = `{"pre_due_hour":8,"due_today_hour":10,"grace_hour":12}`

	reminderThirdCfg = `{"pre_due_hour":7,"due_today_hour":9,"grace_hour":13}`
	creditConfig     = `{"default_amount_minor":100,"max_amount_minor":1000,"valid_days":30}`
	creditAltCfg     = `{"default_amount_minor":200,"max_amount_minor":2000,"valid_days":60}`
)

// testClock is a mutable business clock. Fixed is embedded only to satisfy the
// calendar helpers of the Clock contract; the policy code uses Now alone.
type testClock struct {
	adapterclock.Fixed

	mu  sync.RWMutex
	now time.Time
}

func newTestClock(now time.Time) *testClock {
	return &testClock{Fixed: adapterclock.NewFixed(now, time.UTC), now: now}
}

func (c *testClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
}

// policyFixture owns a unique schema inside an explicitly supplied disposable
// database. No scenario reads another scenario's data.
type policyFixture struct {
	ctx      context.Context
	dsn      string
	schema   string
	pool     *postgres.Pool
	uc       *policymanagementuc.UseCase
	runtime  *policymanagementuc.Runtime
	registry *dynamicpolicy.Registry
	clock    *testClock
	store    repo.ManagedPolicy
	ownerSeq atomic.Uint64
}

func currentRegistry(t testing.TB) *dynamicpolicy.Registry {
	t.Helper()

	registry, err := dynamicpolicy.NewRegistry(
		merchantprovisioningv1.Family(),
		configuredcheckout.Family(),
		initialcreditlimit.Family(),
		collectionsv3.Family(),
		reminderv1.Family(),
		merchantcommission.Family(),
		customerfinancingfee.Family(),
		merchantsettlement.Family(),
	)
	require.NoError(t, err)

	return registry
}

func openPool(ctx context.Context, t testing.TB, dsn, schema string) *postgres.Pool {
	t.Helper()

	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)

	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	cfg.MaxConns = 24

	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)

	return pool
}

func newPolicyFixture(t *testing.T) *policyFixture {
	t.Helper()

	return newPolicyFixtureWithTimeout(t, 3*time.Minute)
}

func newPolicyFixtureWithTimeout(t *testing.T, timeout time.Duration) *policyFixture {
	t.Helper()

	dsn := os.Getenv("COLLECTIONS_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "COLLECTIONS_TEST_DATABASE_URL must point at a disposable PostgreSQL database")

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)

	schema := "policy_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	pool := openPool(ctx, t, dsn, schema)

	t.Cleanup(func() { _ = pool.Close() })

	_, err := pool.Pool.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)

	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer dropCancel()

		_, _ = pool.Pool.Exec(dropCtx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	})

	// Baseline DDL is shared with the other integration suites. Managed
	// database permissions are intentionally not replayed in a disposable
	// schema owned by the test administrator.
	ddl, err := os.ReadFile("../../../adapter/db/postgres/migrationsrp/000_schema.sql")
	require.NoError(t, err)

	baseline := strings.SplitN(string(ddl), "-- MANAGED DATABASE PERMISSIONS: canonical initial grants (pre-release)", 2)[0]
	baseline = rewriteFixtureSchemaSQL(baseline, schema)

	_, err = pool.Pool.Exec(ctx, baseline)
	require.NoError(t, err)

	clk := newTestClock(time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC))
	registry := currentRegistry(t)
	store := managedpolicyrp.New()

	uc, err := policymanagementuc.New(pool, store, decisionrp.New(), clk, registry)
	require.NoError(t, err)

	runtime, err := newPostgresPolicyRuntime(t, store, registry, clk)
	require.NoError(t, err)

	return &policyFixture{
		ctx:      ctx,
		dsn:      dsn,
		schema:   schema,
		pool:     pool,
		uc:       uc,
		runtime:  runtime,
		registry: registry,
		clock:    clk,
		store:    store,
	}
}

func newPostgresPolicyRuntime(
	t *testing.T,
	store repo.ManagedPolicy,
	registry *dynamicpolicy.Registry,
	clk *testClock,
) (*policymanagementuc.Runtime, error) {
	t.Helper()

	return policymanagementuc.NewRuntime(
		store,
		registry,
		clk,
		checkoutdecisionallocationrp.New(),
		financingplanrp.New(),
	)
}

func rewriteFixtureSchemaSQL(sql, schema string) string {
	out := strings.ReplaceAll(sql, "SET search_path TO bnpl;", "SET search_path TO "+schema+";")
	out = strings.ReplaceAll(out, "bnpl.", schema+".")
	out = strings.ReplaceAll(out, "SET search_path = bnpl, pg_temp", "SET search_path = "+schema+", pg_temp")
	out = strings.ReplaceAll(out, "pg_catalog, bnpl", "pg_catalog, "+schema)

	return out
}

// secondPool opens an independent connection pool on the same schema so a
// scenario can prove cross-connection visibility and fencing.
func (f *policyFixture) secondPool(t *testing.T) *postgres.Pool {
	t.Helper()

	pool := openPool(f.ctx, t, f.dsn, f.schema)
	t.Cleanup(func() { _ = pool.Close() })

	return pool
}

func (f *policyFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()

	_, err := f.pool.Pool.Exec(f.ctx, sql, args...)
	require.NoError(t, err)
}

func (f *policyFixture) scalar(t *testing.T, sql string, args ...any) int {
	t.Helper()

	var n int

	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, sql, args...).Scan(&n))

	return n
}

func (f *policyFixture) seedOwner(t *testing.T) uuid.UUID {
	t.Helper()

	var id uuid.UUID

	nationalCode := fmt.Sprintf("%010d", 1_000_000_000+f.ownerSeq.Add(1))
	err := f.pool.Pool.QueryRow(f.ctx, "INSERT INTO credit_owners(national_code) VALUES ($1) RETURNING id", nationalCode).Scan(&id)
	require.NoError(t, err)

	return id
}

func (f *policyFixture) newDraft(t *testing.T, family, configuration string, maker uuid.UUID) (policyID, versionID uuid.UUID) {
	t.Helper()

	policyID, versionID = uuid.New(), uuid.New()

	_, err := f.uc.CreatePolicy(f.ctx, policymanagementuc.DefinitionInput{
		ID:     policyID,
		Family: family,
		Code:   "p_" + strings.ReplaceAll(policyID.String(), "-", "")[:16],
		Name:   "integration policy",
	}, maker)
	require.NoError(t, err)

	version, err := f.uc.CreateVersion(f.ctx, policyID, policymanagementuc.VersionInput{
		ID:            versionID,
		Version:       1,
		Configuration: json.RawMessage(configuration),
	}, maker)
	require.NoError(t, err)
	require.Equal(t, 1, version.Revision)
	require.Nil(t, version.PublishedAt)

	return policyID, versionID
}

func (f *policyFixture) publish(t *testing.T, policyID, versionID uuid.UUID, revision int, checker uuid.UUID) model.ManagedPolicyVersion {
	t.Helper()

	version, err := f.uc.Publish(f.ctx, policyID, versionID, policymanagementuc.PublishInput{
		CommandID:        uuid.New(),
		ExpectedRevision: revision,
		Reason:           "integration publish",
	}, checker)
	require.NoError(t, err)
	require.NotNil(t, version.PublishedAt)

	return version
}

func (f *policyFixture) newPublished(t *testing.T, family, configuration string) (policyID, versionID uuid.UUID) {
	t.Helper()

	maker, checker := uuid.New(), uuid.New()
	policyID, versionID = f.newDraft(t, family, configuration, maker)
	f.publish(t, policyID, versionID, 1, checker)

	return policyID, versionID
}

func (f *policyFixture) activate(versionID uuid.UUID, scope, subject string, priority int, actor uuid.UUID) (model.ManagedPolicyAssignment, error) {
	return f.uc.Activate(f.ctx, policymanagementuc.AssignmentInput{
		ID:        uuid.New(),
		Scope:     scope,
		SubjectID: subject,
		VersionID: versionID,
		Priority:  priority,
		ValidFrom: f.clock.Now(),
		Reason:    "integration activation",
	}, actor)
}

func (f *policyFixture) mustActivate(t *testing.T, versionID uuid.UUID, scope, subject string, priority int) model.ManagedPolicyAssignment {
	t.Helper()

	assignment, err := f.activate(versionID, scope, subject, priority, uuid.New())
	require.NoError(t, err)

	return assignment
}

func (f *policyFixture) resolve(pool repo.Pool, family string, scopes ...dynamicpolicy.Scope) (dynamicpolicy.Candidate, error) {
	var selected dynamicpolicy.Candidate

	err := pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var e error

			selected, e = f.runtime.Resolve(ctx, tx, family, nil, scopes...)

			return e
		})
	})

	return selected, err
}

func ownerScope(owner uuid.UUID) dynamicpolicy.Scope {
	return dynamicpolicy.Scope{Type: "credit_owner", ID: owner.String()}
}

// effectiveAt returns the effective managed assignments of one partition.
func (f *policyFixture) effectiveAt(t *testing.T, family, scope, subject string, at time.Time) map[uuid.UUID]int {
	t.Helper()

	rows, err := f.pool.Pool.Query(
		f.ctx,
		`SELECT id,priority FROM policy_assignments
 WHERE managed_version_id IS NOT NULL AND policy_family=$1 AND subject_type=$2 AND subject_id=$3
   AND valid_from<=$4 AND (valid_until IS NULL OR valid_until>$4)`,
		family,
		scope,
		subject,
		at,
	)
	require.NoError(t, err)

	defer rows.Close()

	out := map[uuid.UUID]int{}

	for rows.Next() {
		var (
			id       uuid.UUID
			priority int
		)

		require.NoError(t, rows.Scan(&id, &priority))

		out[id] = priority
	}

	require.NoError(t, rows.Err())

	return out
}

// runConcurrently releases n goroutines at the same instant.
func runConcurrently(n int, fn func(i int) error) []error {
	var (
		wg      sync.WaitGroup
		results = make([]error, n)
		start   = make(chan struct{})
	)

	for i := range n {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			results[i] = fn(i)
		}()
	}

	close(start)
	wg.Wait()

	return results
}

func partition(errs []error) (succeeded int, conflicts int) {
	for _, err := range errs {
		switch {
		case err == nil:
			succeeded++

		case cerr.IsCode(err, cerr.CodeConflict):
			conflicts++
		}
	}

	return succeeded, conflicts
}

func requireCode(t *testing.T, err error, code cerr.Code) {
	t.Helper()

	require.Error(t, err)
	require.True(t, cerr.IsCode(err, code), "want %s, got %v", code, err)
}

// 1. Draft -> EditDraft optimistic conflict -> maker/checker -> Activate -> Expire.
func TestPostgreSQLPolicyMaker_DraftPublishActivateExpireLifecycle(t *testing.T) {
	f := newPolicyFixture(t)
	maker, editor, checker := uuid.New(), uuid.New(), uuid.New()
	policyID, versionID := f.newDraft(t, reminderv1.FamilyCode, reminderConfig, maker)

	edited, err := f.uc.EditDraft(f.ctx, policyID, versionID, policymanagementuc.VersionInput{
		CommandID:        uuid.New(),
		Configuration:    json.RawMessage(reminderAltCfg),
		ExpectedRevision: 1,
	}, editor)
	require.NoError(t, err)
	require.Equal(t, 2, edited.Revision)
	require.JSONEq(t, reminderAltCfg, string(edited.Configuration))

	// A stale optimistic revision must be rejected and must not change the draft.
	_, err = f.uc.EditDraft(f.ctx, policyID, versionID, policymanagementuc.VersionInput{
		CommandID:        uuid.New(),
		Configuration:    json.RawMessage(reminderConfig),
		ExpectedRevision: 1,
	}, maker)
	requireCode(t, err, cerr.CodeConflict)

	current, err := f.uc.GetVersion(f.ctx, policyID, versionID)
	require.NoError(t, err)
	require.Equal(t, 2, current.Revision)
	require.JSONEq(t, reminderAltCfg, string(current.Configuration))

	publish := func(actor uuid.UUID, revision int) (model.ManagedPolicyVersion, error) {
		return f.uc.Publish(f.ctx, policyID, versionID, policymanagementuc.PublishInput{
			CommandID:        uuid.New(),
			ExpectedRevision: revision,
			Reason:           "four eyes",
		}, actor)
	}

	// Maker/checker: neither the creator nor any editor may publish.
	_, err = publish(maker, 2)
	requireCode(t, err, cerr.CodeForbidden)

	_, err = publish(editor, 2)
	requireCode(t, err, cerr.CodeForbidden)

	// A stale publish revision loses to optimistic locking.
	_, err = publish(checker, 1)
	requireCode(t, err, cerr.CodeConflict)

	published, err := publish(checker, 2)
	require.NoError(t, err)
	require.NotNil(t, published.PublishedAt)
	require.NotNil(t, published.PublishedBy)
	require.Equal(t, checker, *published.PublishedBy)

	// Published content is immutable at the use-case layer as well.
	_, err = f.uc.EditDraft(f.ctx, policyID, versionID, policymanagementuc.VersionInput{
		CommandID:        uuid.New(),
		Configuration:    json.RawMessage(reminderConfig),
		ExpectedRevision: published.Revision,
	}, maker)
	requireCode(t, err, cerr.CodeConflict)

	// A published version has no runtime effect until it is activated.
	_, err = f.resolve(f.pool, reminderv1.FamilyCode)
	require.Error(t, err)

	assignment, err := f.activate(versionID, "", "", 10, checker)
	require.NoError(t, err)
	require.Equal(t, "global", assignment.Scope)
	require.Equal(t, "*", assignment.SubjectID)

	selected, err := f.resolve(f.pool, reminderv1.FamilyCode)
	require.NoError(t, err)
	require.Equal(t, policyID.String(), selected.PolicyID)
	require.Equal(t, "1", selected.Version)
	require.JSONEq(t, reminderAltCfg, string(selected.Configuration))

	f.clock.Advance(time.Minute)

	expired, err := f.uc.Expire(f.ctx, assignment.ID, policymanagementuc.ExpireInput{
		CommandID:  uuid.New(),
		ValidUntil: f.clock.Now(),
		Reason:     "retire",
	}, checker)
	require.NoError(t, err)
	require.NotNil(t, expired.ValidUntil)

	// Expiry is a business-time fact: no job or cache TTL is needed.
	_, err = f.resolve(f.pool, reminderv1.FamilyCode)
	require.Error(t, err)

	// An expiration can only shorten the interval; it is not repeatable.
	_, err = f.uc.Expire(f.ctx, assignment.ID, policymanagementuc.ExpireInput{
		CommandID:  uuid.New(),
		ValidUntil: f.clock.Now(),
		Reason:     "retire again",
	}, checker)
	requireCode(t, err, cerr.CodeConflict)

	// publish, activate and expire each leave one governance decision.
	require.Equal(t, 3, f.scalar(t, `SELECT count(*) FROM decisions WHERE type='policy_governance'`))
	require.Equal(t, 3, f.scalar(t, `SELECT count(*) FROM decision_reasons`))
}

// 2. Command receipt replay and fingerprint conflict.
func TestPostgreSQLPolicyMaker_CommandReceiptReplayAndFingerprintConflict(t *testing.T) {
	f := newPolicyFixture(t)
	maker, checker := uuid.New(), uuid.New()
	policyID, versionID := f.newDraft(t, reminderv1.FamilyCode, reminderConfig, maker)

	edit := policymanagementuc.VersionInput{
		CommandID:        uuid.New(),
		Configuration:    json.RawMessage(reminderAltCfg),
		ExpectedRevision: 1,
	}

	first, err := f.uc.EditDraft(f.ctx, policyID, versionID, edit, maker)
	require.NoError(t, err)
	require.Equal(t, 2, first.Revision)

	// Same command, same body: the original response is replayed even though the
	// draft's revision has moved on, and no second edit is applied.
	replay, err := f.uc.EditDraft(f.ctx, policyID, versionID, edit, maker)
	require.NoError(t, err)
	require.Equal(t, first.Revision, replay.Revision)

	current, err := f.uc.GetVersion(f.ctx, policyID, versionID)
	require.NoError(t, err)
	require.Equal(t, 2, current.Revision)

	// Same command_id with a different body is an idempotency conflict.
	different := edit
	different.Configuration = json.RawMessage(reminderConfig)

	_, err = f.uc.EditDraft(f.ctx, policyID, versionID, different, maker)
	requireCode(t, err, cerr.CodeIdempotencyConflict)

	// ...and so is the same body replayed by a different actor.
	_, err = f.uc.EditDraft(f.ctx, policyID, versionID, edit, uuid.New())
	requireCode(t, err, cerr.CodeIdempotencyConflict)

	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM policy_command_receipts WHERE operation='edit_draft' AND command_id=$1`, edit.CommandID))

	publish := policymanagementuc.PublishInput{CommandID: uuid.New(), ExpectedRevision: 2, Reason: "approve"}

	published, err := f.uc.Publish(f.ctx, policyID, versionID, publish, checker)
	require.NoError(t, err)

	replayed, err := f.uc.Publish(f.ctx, policyID, versionID, publish, checker)
	require.NoError(t, err)
	require.Equal(t, published.Revision, replayed.Revision)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM decisions WHERE type='policy_governance' AND reason_codes @> ARRAY['POLICY_VERSION_PUBLISHED']`))

	changed := publish
	changed.Reason = "approve for another reason"

	_, err = f.uc.Publish(f.ctx, policyID, versionID, changed, checker)
	requireCode(t, err, cerr.CodeIdempotencyConflict)

	// Activation uses its assignment id as the command identity.
	assignmentID := uuid.New()
	activation := policymanagementuc.AssignmentInput{
		ID:        assignmentID,
		VersionID: versionID,
		Priority:  5,
		ValidFrom: f.clock.Now(),
		Reason:    "go live",
	}

	assignment, err := f.uc.Activate(f.ctx, activation, checker)
	require.NoError(t, err)

	again, err := f.uc.Activate(f.ctx, activation, checker)
	require.NoError(t, err)
	require.Equal(t, assignment.ID, again.ID)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM policy_assignments WHERE id=$1`, assignmentID))

	activation.Priority = 6

	_, err = f.uc.Activate(f.ctx, activation, checker)
	requireCode(t, err, cerr.CodeIdempotencyConflict)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM policy_assignments WHERE managed_version_id IS NOT NULL`))
}

// 3. Concurrent Publish of the same draft revision: exactly one wins.
func TestPostgreSQLPolicyMaker_ConcurrentPublishSameDraftRevision(t *testing.T) {
	f := newPolicyFixture(t)
	policyID, versionID := f.newDraft(t, reminderv1.FamilyCode, reminderConfig, uuid.New())

	const workers = 8

	errs := runConcurrently(workers, func(int) error {
		_, err := f.uc.Publish(f.ctx, policyID, versionID, policymanagementuc.PublishInput{
			CommandID:        uuid.New(),
			ExpectedRevision: 1,
			Reason:           "race",
		}, uuid.New())

		return err
	})

	succeeded, conflicts := partition(errs)
	require.Equal(t, 1, succeeded, "errors: %v", errs)
	require.Equal(t, workers-1, conflicts, "errors: %v", errs)

	version, err := f.uc.GetVersion(f.ctx, policyID, versionID)
	require.NoError(t, err)
	require.Equal(t, 2, version.Revision)
	require.NotNil(t, version.PublishedAt)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM decisions WHERE type='policy_governance'`))
}

// 4. Concurrent Activate with the same priority in one partition: one conflict.
func TestPostgreSQLPolicyMaker_ConcurrentActivateOverlappingPriority(t *testing.T) {
	f := newPolicyFixture(t)
	_, versionID := f.newPublished(t, reminderv1.FamilyCode, reminderConfig)

	const workers = 6

	errs := runConcurrently(workers, func(int) error {
		_, err := f.activate(versionID, "global", "*", 50, uuid.New())

		return err
	})

	succeeded, conflicts := partition(errs)
	require.Equal(t, 1, succeeded, "errors: %v", errs)
	require.Equal(t, workers-1, conflicts, "errors: %v", errs)
	require.Len(t, f.effectiveAt(t, reminderv1.FamilyCode, "global", "*", f.clock.Now()), 1)

	// A different priority in the same partition is still admitted.
	_, err := f.activate(versionID, "global", "*", 51, uuid.New())
	require.NoError(t, err)
}

// 5. Reorder within a partition succeeds; a cross-subject reorder fails.
func TestPostgreSQLPolicyMaker_ReorderSamePartitionAndRejectCrossSubject(t *testing.T) {
	f := newPolicyFixture(t)
	ownerA, ownerB := f.seedOwner(t), f.seedOwner(t)
	_, lowVersion := f.newPublished(t, initialcreditlimit.FamilyCode, creditConfig)
	_, highVersion := f.newPublished(t, initialcreditlimit.FamilyCode, creditAltCfg)

	low := f.mustActivate(t, lowVersion, "credit_owner", ownerA.String(), 10)
	high := f.mustActivate(t, highVersion, "credit_owner", ownerA.String(), 20)
	foreign := f.mustActivate(t, lowVersion, "credit_owner", ownerB.String(), 5)

	before, err := f.resolve(f.pool, initialcreditlimit.FamilyCode, ownerScope(ownerA))
	require.NoError(t, err)
	require.JSONEq(t, creditAltCfg, string(before.Configuration))

	f.clock.Advance(time.Minute)

	// Mixed partitions are rejected atomically; nothing changes.
	_, err = f.uc.Reorder(f.ctx, policymanagementuc.ReorderInput{
		CommandID: uuid.New(),
		Family:    initialcreditlimit.FamilyCode,
		Scope:     "credit_owner",
		SubjectID: ownerA.String(),
		Reason:    "cross subject",
		Items: []policymanagementuc.ReorderItem{
			{AssignmentID: low.ID, ReplacementID: uuid.New(), Priority: 30},
			{AssignmentID: foreign.ID, ReplacementID: uuid.New(), Priority: 31},
		},
	}, uuid.New())
	requireCode(t, err, cerr.CodeConflict)
	require.Len(t, f.effectiveAt(t, initialcreditlimit.FamilyCode, "credit_owner", ownerA.String(), f.clock.Now()), 2)
	require.Equal(t, 3, f.scalar(t, `SELECT count(*) FROM policy_assignments WHERE managed_version_id IS NOT NULL`))

	// Swapping two priorities in the same partition is atomic: no transient
	// overlap is visible to the conflict check.
	replacementLow, replacementHigh := uuid.New(), uuid.New()

	out, err := f.uc.Reorder(f.ctx, policymanagementuc.ReorderInput{
		CommandID: uuid.New(),
		Family:    initialcreditlimit.FamilyCode,
		Scope:     "credit_owner",
		SubjectID: ownerA.String(),
		Reason:    "swap",
		Items: []policymanagementuc.ReorderItem{
			{AssignmentID: low.ID, ReplacementID: replacementLow, Priority: 20},
			{AssignmentID: high.ID, ReplacementID: replacementHigh, Priority: 10},
		},
	}, uuid.New())
	require.NoError(t, err)
	require.Len(t, out, 2)

	effective := f.effectiveAt(t, initialcreditlimit.FamilyCode, "credit_owner", ownerA.String(), f.clock.Now())
	require.Equal(t, map[uuid.UUID]int{replacementLow: 20, replacementHigh: 10}, effective)

	after, err := f.resolve(f.pool, initialcreditlimit.FamilyCode, ownerScope(ownerA))
	require.NoError(t, err)
	require.JSONEq(t, creditConfig, string(after.Configuration), "the swapped higher priority must now win")

	// The unrelated owner is untouched.
	require.Equal(t, map[uuid.UUID]int{foreign.ID: 5}, f.effectiveAt(t, initialcreditlimit.FamilyCode, "credit_owner", ownerB.String(), f.clock.Now()))
}

// 6. The 1000-candidate cap fails closed instead of silently truncating.
func TestPostgreSQLPolicyMaker_CandidateCapFailsClosed(t *testing.T) {
	f := newPolicyFixture(t)

	bulk := func(t *testing.T, family string, policyID, versionID uuid.UUID, scope, subject string, from, to int) {
		t.Helper()

		f.exec(
			t,
			`INSERT INTO policy_assignments (id,managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,priority,reason,source,valid_from,valid_until,created_by,created_at,updated_at)
 SELECT gen_random_uuid(),$1,$2,$3,'1',$4,$5,g,'bulk seed','policy_maker',$6,NULL,'seed',$6,$6 FROM generate_series($7::int,$8::int) g`,
			versionID,
			family,
			policyID.String(),
			scope,
			subject,
			f.clock.Now().Add(-time.Hour),
			from,
			to,
		)
	}

	t.Run("global scope", func(t *testing.T) {
		policyID, versionID := f.newPublished(t, reminderv1.FamilyCode, reminderConfig)

		// Exactly at the limit still resolves; the highest priority wins.
		bulk(t, reminderv1.FamilyCode, policyID, versionID, "global", "*", 1, 1000)

		selected, err := f.resolve(f.pool, reminderv1.FamilyCode)
		require.NoError(t, err)
		require.Equal(t, 1000, selected.Priority)

		// One more effective candidate must fail closed, not truncate, even though
		// the previous snapshot is cached: the revision fence forces a reload.
		bulk(t, reminderv1.FamilyCode, policyID, versionID, "global", "*", 1001, 1001)

		_, err = f.resolve(f.pool, reminderv1.FamilyCode)
		requireCode(t, err, cerr.CodeServiceUnavailable)
		require.ErrorContains(t, err, "candidate limit exceeded")
	})

	t.Run("credit owner scope", func(t *testing.T) {
		policyID, versionID := f.newPublished(t, initialcreditlimit.FamilyCode, creditConfig)
		owner := f.seedOwner(t)

		bulk(t, initialcreditlimit.FamilyCode, policyID, versionID, "credit_owner", owner.String(), 1, 1000)

		selected, err := f.resolve(f.pool, initialcreditlimit.FamilyCode, ownerScope(owner))
		require.NoError(t, err)
		require.Equal(t, 1000, selected.Priority)

		bulk(t, initialcreditlimit.FamilyCode, policyID, versionID, "credit_owner", owner.String(), 1001, 1001)

		_, err = f.resolve(f.pool, initialcreditlimit.FamilyCode, ownerScope(owner))
		requireCode(t, err, cerr.CodeServiceUnavailable)
		require.ErrorContains(t, err, "candidate limit exceeded")
	})
}

// 7. Revision fencing across two independent pool connections.
func TestPostgreSQLPolicyMaker_RevisionFencingAcrossConnections(t *testing.T) {
	f := newPolicyFixture(t)
	poolB := f.secondPool(t)
	_, v1 := f.newPublished(t, reminderv1.FamilyCode, reminderConfig)
	_, v2 := f.newPublished(t, reminderv1.FamilyCode, reminderAltCfg)

	// Populate the Runtime's compiled cache on connection B before any write.
	_, err := f.resolve(poolB, reminderv1.FamilyCode)
	require.Error(t, err)

	// Activate on A (use case pool); resolve on B must observe the new revision.
	first := f.mustActivate(t, v1, "global", "*", 10)

	selected, err := f.resolve(poolB, reminderv1.FamilyCode)
	require.NoError(t, err)
	require.Equal(t, first.PolicyID, selected.PolicyID)

	second := f.mustActivate(t, v2, "global", "*", 20)

	selected, err = f.resolve(poolB, reminderv1.FamilyCode)
	require.NoError(t, err)
	require.Equal(t, second.PolicyID, selected.PolicyID, "stale cached revision must not be served")

	// A writer that holds the family lock but has not committed blocks readers on
	// B; once it commits the reader sees the new revision, never the old one.
	policyUUID3, v3 := f.newPublished(t, reminderv1.FamilyCode, reminderThirdCfg)
	policyID3 := policyUUID3.String()

	tx, err := f.pool.Pool.Begin(f.ctx)
	require.NoError(t, err)

	defer func() { _ = tx.Rollback(f.ctx) }()

	_, err = tx.Exec(f.ctx, `SELECT pg_advisory_xact_lock(hashtextextended('bnpl.policy:' || $1,0))`, reminderv1.FamilyCode)
	require.NoError(t, err)

	_, err = tx.Exec(
		f.ctx,
		`INSERT INTO policy_assignments (id,managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,priority,reason,source,valid_from,valid_until,created_by,created_at,updated_at)
 VALUES (gen_random_uuid(),$1,$2,$3,'1','global','*',30,'fence','policy_maker',$4,NULL,'seed',$4,$4)`,
		v3,
		reminderv1.FamilyCode,
		policyID3,
		f.clock.Now().Add(-time.Minute),
	)
	require.NoError(t, err)

	type result struct {
		candidate dynamicpolicy.Candidate
		err       error
	}

	done := make(chan result, 1)

	go func() {
		candidate, e := f.resolve(poolB, reminderv1.FamilyCode)
		done <- result{candidate, e}
	}()

	select {
	case <-done:
		t.Fatal("resolve on connection B must wait for the uncommitted family writer")

	case <-time.After(500 * time.Millisecond):
	}

	require.NoError(t, tx.Commit(f.ctx))

	select {
	case got := <-done:
		require.NoError(t, got.err)
		require.Equal(t, policyID3, got.candidate.PolicyID)
		require.Equal(t, 30, got.candidate.Priority)

	case <-time.After(10 * time.Second):
		t.Fatal("resolve did not complete after the writer committed")
	}
}

// 8. Historical resolution outlives the assignment and fails closed for an
// evaluator that is not registered.
func TestPostgreSQLPolicyMaker_HistoricalResolutionAfterExpiry(t *testing.T) {
	f := newPolicyFixture(t)
	policyID, versionID := f.newPublished(t, reminderv1.FamilyCode, reminderConfig)
	assignment := f.mustActivate(t, versionID, "global", "*", 10)

	f.clock.Advance(time.Minute)

	_, err := f.uc.Expire(f.ctx, assignment.ID, policymanagementuc.ExpireInput{
		CommandID:  uuid.New(),
		ValidUntil: f.clock.Now(),
		Reason:     "retire",
	}, uuid.New())
	require.NoError(t, err)

	_, err = f.resolve(f.pool, reminderv1.FamilyCode)
	require.Error(t, err, "expired assignment must not resolve currently")

	ref := policy.Ref{ID: policyID.String(), Version: "1"}

	historical := func(t *testing.T, runtime *policymanagementuc.Runtime, family string, ref policy.Ref) (model.ManagedPolicyVersion, error) {
		t.Helper()

		var version model.ManagedPolicyVersion

		err := f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			var e error

			version, e = runtime.Historical(ctx, conn, family, ref)

			return e
		})

		return version, err
	}

	// A fresh Runtime has no history cache, so this is a real database read.
	fresh, err := newPostgresPolicyRuntime(t, f.store, f.registry, f.clock)
	require.NoError(t, err)

	version, err := historical(t, fresh, reminderv1.FamilyCode, ref)
	require.NoError(t, err)
	require.Equal(t, versionID, version.ID)
	require.JSONEq(t, reminderConfig, string(version.Configuration))

	// The same reference is never reinterpreted under another family...
	_, err = historical(t, fresh, initialcreditlimit.FamilyCode, ref)
	require.Error(t, err)

	// ...nor an unknown version, nor an unpublished draft.
	_, err = historical(t, fresh, reminderv1.FamilyCode, policy.Ref{ID: policyID.String(), Version: "99"})
	require.Error(t, err)

	draftPolicy, _ := f.newDraft(t, reminderv1.FamilyCode, reminderConfig, uuid.New())

	_, err = historical(t, fresh, reminderv1.FamilyCode, policy.Ref{ID: draftPolicy.String(), Version: "1"})
	require.Error(t, err)

	// A deployment that no longer registers the persisted evaluator version
	// fails closed instead of interpreting the configuration with new code.
	future := reminderv1.Family()
	future.EvaluatorVersion = "v2"

	futureRegistry, err := dynamicpolicy.NewRegistry(future)
	require.NoError(t, err)

	futureRuntime, err := newPostgresPolicyRuntime(t, f.store, futureRegistry, f.clock)
	require.NoError(t, err)

	_, err = historical(t, futureRuntime, reminderv1.FamilyCode, ref)
	require.Error(t, err)
	require.ErrorIs(t, err, dynamicpolicy.ErrEvaluatorUnavailable)
}

// 9. DB triggers make published content immutable even for raw SQL.
func TestPostgreSQLPolicyMaker_PublishedVersionTriggerImmutability(t *testing.T) {
	f := newPolicyFixture(t)
	maker := uuid.New()
	_, draftID := f.newDraft(t, reminderv1.FamilyCode, reminderConfig, maker)
	_, publishedID := f.newPublished(t, reminderv1.FamilyCode, reminderConfig)

	requireCheckViolation := func(t *testing.T, sql string, args ...any) {
		t.Helper()

		_, err := f.pool.Pool.Exec(f.ctx, sql, args...)
		require.Error(t, err)

		var pgErr *pgconn.PgError

		require.True(t, errors.As(err, &pgErr), "want a PostgreSQL error, got %v", err)
		require.Equal(t, "23514", pgErr.Code, pgErr.Message)
	}

	// Content, even with a legitimate-looking revision bump.
	requireCheckViolation(t, `UPDATE policy_versions SET configuration=$2::jsonb,revision=revision+1 WHERE id=$1`, publishedID, reminderAltCfg)
	requireCheckViolation(t, `UPDATE policy_versions SET conditions='{"field":"x"}'::jsonb,revision=revision+1 WHERE id=$1`, publishedID)

	// Identity, evaluator and revision rules.
	requireCheckViolation(t, `UPDATE policy_versions SET evaluator_version='v9',revision=revision+1 WHERE id=$1`, publishedID)
	requireCheckViolation(t, `UPDATE policy_versions SET revision=revision+5 WHERE id=$1`, publishedID)

	// Unpublishing is a mutation of a published row.
	requireCheckViolation(t, `UPDATE policy_versions SET published_at=NULL,published_by=NULL,revision=revision+1 WHERE id=$1`, publishedID)

	// Drafts still obey the evaluator-immutability and revision rules.
	requireCheckViolation(t, `UPDATE policy_versions SET evaluator_version='v9',revision=revision+1 WHERE id=$1`, draftID)
	requireCheckViolation(t, `UPDATE policy_versions SET configuration=$2::jsonb WHERE id=$1`, draftID, reminderAltCfg)

	// Publishing together with a content edit is rejected as well.
	requireCheckViolation(t, `UPDATE policy_versions SET configuration=$2::jsonb,published_at=now(),published_by=gen_random_uuid(),revision=revision+1 WHERE id=$1`, draftID, reminderAltCfg)

	// Nothing above changed the published row.
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM policy_versions WHERE id=$1 AND revision=2 AND published_at IS NOT NULL AND configuration=$2::jsonb`, publishedID, reminderConfig))
}

// 10. Reorder vs Expire on the same assignments serialize under the family lock.
func TestPostgreSQLPolicyMaker_ReorderExpireRaceStaysConsistent(t *testing.T) {
	f := newPolicyFixture(t)
	_, lowVersion := f.newPublished(t, initialcreditlimit.FamilyCode, creditConfig)
	_, highVersion := f.newPublished(t, initialcreditlimit.FamilyCode, creditAltCfg)

	const rounds = 8

	reorderWins, expireWins := 0, 0

	for round := range rounds {
		owner := f.seedOwner(t)
		low := f.mustActivate(t, lowVersion, "credit_owner", owner.String(), 10)
		high := f.mustActivate(t, highVersion, "credit_owner", owner.String(), 20)

		f.clock.Advance(time.Minute)

		now := f.clock.Now()
		replacementLow, replacementHigh := uuid.New(), uuid.New()

		errs := runConcurrently(2, func(i int) error {
			if i == 0 {
				_, err := f.uc.Reorder(f.ctx, policymanagementuc.ReorderInput{
					CommandID: uuid.New(),
					Family:    initialcreditlimit.FamilyCode,
					Scope:     "credit_owner",
					SubjectID: owner.String(),
					Reason:    "race reorder",
					Items: []policymanagementuc.ReorderItem{
						{AssignmentID: low.ID, ReplacementID: replacementLow, Priority: 20},
						{AssignmentID: high.ID, ReplacementID: replacementHigh, Priority: 10},
					},
				}, uuid.New())

				return err
			}

			_, err := f.uc.Expire(f.ctx, high.ID, policymanagementuc.ExpireInput{
				CommandID:  uuid.New(),
				ValidUntil: now,
				Reason:     "race expire",
			}, uuid.New())

			return err
		})

		// The two commands touch the same assignment under one family lock, so
		// exactly one wins; the loser fails atomically with a conflict.
		require.NoError(t, errors.Join(unexpected(errs)...), "round %d: %v", round, errs)

		succeeded, conflicts := partition(errs)
		require.Equal(t, 1, succeeded, "round %d: %v", round, errs)
		require.Equal(t, 1, conflicts, "round %d: %v", round, errs)

		effective := f.effectiveAt(t, initialcreditlimit.FamilyCode, "credit_owner", owner.String(), now)

		priorities := map[int]int{}

		for _, priority := range effective {
			priorities[priority]++
		}

		for priority, count := range priorities {
			require.Equal(t, 1, count, "round %d: priority %d is effective %d times", round, priority, count)
		}

		if errs[0] == nil {
			reorderWins++

			require.Equal(t, map[uuid.UUID]int{replacementLow: 20, replacementHigh: 10}, effective, "round %d", round)
			require.Equal(t, 0, f.scalar(t, `SELECT count(*) FROM decisions WHERE target_id=$1 AND reason_codes @> ARRAY['POLICY_ASSIGNMENT_EXPIRED']`, high.ID))
		} else {
			expireWins++

			require.Equal(t, map[uuid.UUID]int{low.ID: 10}, effective, "round %d", round)
			require.Equal(t, 0, f.scalar(t, `SELECT count(*) FROM policy_assignments WHERE id=ANY($1)`, []uuid.UUID{replacementLow, replacementHigh}))
			require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM decisions WHERE target_id=$1 AND reason_codes @> ARRAY['POLICY_ASSIGNMENT_EXPIRED']`, high.ID))
		}
	}

	t.Logf("reorder won %d rounds, expire won %d rounds", reorderWins, expireWins)
}

// unexpected returns errors that are neither nil nor a use-case Conflict.
func unexpected(errs []error) []error {
	var out []error

	for _, err := range errs {
		if err != nil && !cerr.IsCode(err, cerr.CodeConflict) {
			out = append(out, err)
		}
	}

	return out
}
