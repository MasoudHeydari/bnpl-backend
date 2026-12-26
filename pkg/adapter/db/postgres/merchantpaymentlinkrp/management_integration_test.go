//go:build development && integration

package merchantpaymentlinkrp_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantoutletrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	cachenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/cache/noop"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	linkuc "github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

type stageTwoCommercialReference struct{ extmerchant.ReferenceClient }

func (stageTwoCommercialReference) GetMerchant(
	_ context.Context,
	mid model.ExternalMerchantID,
) (extmerchant.MerchantRef, error) {
	return extmerchant.MerchantRef{
		MerchantID:       mid,
		CommercialStatus: extmerchant.OperationalStatusActive,
		AggregateVersion: 1,
	}, nil
}

func (stageTwoCommercialReference) GetOutlet(
	_ context.Context,
	mid model.ExternalMerchantID,
	oid model.ExternalOutletID,
) (extmerchant.OutletRef, error) {
	return extmerchant.OutletRef{
		MerchantID:       mid,
		OutletID:         oid,
		Status:           extmerchant.OperationalStatusActive,
		Presences:        []model.OutletPresence{model.OutletPresenceVirtual},
		AggregateVersion: 1,
		Versions:         extmerchant.ReferenceVersions{MerchantAggregateVersion: 1, OutletAggregateVersion: 1},
	}, nil
}

type pgLinkFixture struct {
	ctx      context.Context
	pool     *postgres.Pool
	schema   string
	uc       *linkuc.UseCase
	clk      *movingLinkClock
	profile  model.MerchantProfileID
	merchant model.ExternalMerchantID
	now      time.Time
}

func setupPGLinkFixture(t *testing.T) *pgLinkFixture {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	dsn := os.Getenv("COLLECTIONS_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "needs disposable PostgreSQL fixture")
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	schema := "payment_link_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.RuntimeParams["application_name"] = schema
	cfg.MaxConns = 8

	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	_, err = pool.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := pool.Exec(context.WithoutCancel(ctx), "DROP SCHEMA "+schema+" CASCADE")
		if err != nil {
			t.Errorf("cleanup payment link fixture: %v", err)
		}
	})

	ddl, err := os.ReadFile("../migrationsrp/000_schema.sql")
	require.NoError(t, err)
	body := strings.SplitN(string(ddl), "-- MANAGED DATABASE PERMISSIONS: canonical initial grants (pre-release)", 2)[0]
	body = strings.NewReplacer(
		"SET search_path TO bnpl;",
		"SET search_path TO "+schema+";",
		"bnpl.",
		schema+".",
		"pg_catalog, bnpl",
		"pg_catalog, "+schema,
		"SET search_path = bnpl, pg_temp",
		"SET search_path = "+schema+", pg_temp",
	).Replace(body)
	_, err = pool.Exec(ctx, body)
	require.NoError(t, err)

	now := time.Date(2026, time.August, 9, 12, 0, 0, 0, time.UTC)
	reference := stageTwoCommercialReference{}
	clk := &movingLinkClock{Clock: adapterclock.NewFixed(now, time.UTC)}
	uc, err := linkuc.New(
		pool,
		merchantprofilerp.New(),
		merchantoutletrp.New(),
		merchantreferenceversionrp.New(),
		merchantpaymentlinkrp.New(),
		reference,
		clk,
		cachenoop.New(),
		false,
		linkuc.Config{DefaultGrace: time.Hour, MaxGrace: 24 * time.Hour, IssuanceDeliveryTTL: 48 * time.Hour, ExpireBatchSize: 10},
	)
	require.NoError(t, err)
	f := &pgLinkFixture{
		ctx: ctx, pool: pool, schema: schema, uc: uc, clk: clk,
		profile: model.MerchantProfileID(uuid.New()), merchant: model.ExternalMerchantID(uuid.New()), now: now,
	}
	_, err = pool.Exec(
		ctx,
		`INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction)
		VALUES($1,$2,'test','active','low',12,'IR')`,
		f.profile,
		f.merchant,
	)
	require.NoError(t, err)

	return f
}

func (f *pgLinkFixture) seedOutlet(t *testing.T, key string) linkuc.CreateInput {
	t.Helper()

	outlet := model.ExternalOutletID(uuid.New())
	_, err := f.pool.Exec(
		f.ctx,
		`INSERT INTO merchant_outlets(merchant_profile_id,external_merchant_id,external_outlet_id,status,presences,jurisdiction)
		VALUES($1,$2,$3,'active','["VIRTUAL"]','IR')`,
		f.profile,
		f.merchant,
		outlet,
	)
	require.NoError(t, err)

	return linkuc.CreateInput{
		ExternalMerchantID: f.merchant, ExternalOutletID: outlet,
		OutletScope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets}, IdempotencyKey: key,
	}
}

func (f *pgLinkFixture) hold(t *testing.T, query string, id any) (int32, func()) {
	t.Helper()

	tx, err := f.pool.Begin(f.ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		err := tx.Rollback(context.WithoutCancel(f.ctx))
		if err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Errorf("cleanup payment link fence: %v", err)
		}
	})

	var pid int32
	err = tx.QueryRow(f.ctx, query, id).Scan(&pid)
	require.NoError(t, err)

	var once sync.Once
	return pid, func() {
		once.Do(func() { require.NoError(t, tx.Commit(f.ctx)) })
	}
}

func (f *pgLinkFixture) waitForBlocked(t *testing.T, blocker int32, target string, count int) {
	t.Helper()

	require.Eventually(t, func() bool {
		var found int
		err := f.pool.QueryRow(
			f.ctx,
			`WITH RECURSIVE waiting(pid) AS (
			 SELECT $3::integer
			 UNION
			 SELECT a.pid
			 FROM pg_stat_activity a
			 JOIN waiting w ON w.pid = ANY(pg_blocking_pids(a.pid))
			 WHERE a.application_name = $1 AND a.wait_event_type = 'Lock' AND a.query LIKE $2
			)
			SELECT count(*) FROM waiting WHERE pid <> $3`,
			f.schema,
			"%"+target+"%",
			blocker,
		).Scan(&found)
		return err == nil && found >= count
	}, 5*time.Second, 10*time.Millisecond, "expected %d PostgreSQL row-lock waiters querying %s", count, target)
}

func TestPostgreSQLPaymentLinkCreateReceiptsAndOutletScope(t *testing.T) {
	f := setupPGLinkFixture(t)
	input := f.seedOutlet(t, "concurrent-create")
	pid, release := f.hold(t,
		"SELECT pg_backend_pid() FROM merchant_profiles WHERE id = $1 FOR UPDATE",
		f.profile,
	)
	defer release()

	type result struct {
		issued linkuc.CreateOutput
		err    error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			out, err := f.uc.Create(f.ctx, input)
			results <- result{issued: out, err: err}
		}()
	}

	f.waitForBlocked(t, pid, "FROM merchant_profiles WHERE id", 2)
	release()
	first, second := <-results, <-results
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.Equal(t, first.issued.LinkID, second.issued.LinkID)
	require.Equal(t, first.issued.PublicToken, second.issued.PublicToken)
	require.NotEqual(t, first.issued.Replayed, second.issued.Replayed)

	var rows, receipts int
	err := f.pool.QueryRow(f.ctx, `SELECT
		(SELECT count(*) FROM merchant_payment_links),
		(SELECT count(*) FROM merchant_payment_link_issuance_deliveries)`).Scan(&rows, &receipts)
	require.NoError(t, err)
	require.Equal(t, 1, rows)
	require.Equal(t, 1, receipts)

	other := f.seedOutlet(t, "second-outlet")
	secondOutlet, err := f.uc.Create(f.ctx, other)
	require.NoError(t, err)
	selected := model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets, OutletIDs: []model.ExternalOutletID{other.ExternalOutletID}}
	out, err := f.uc.List(f.ctx, linkuc.ListInput{ExternalMerchantID: f.merchant, OutletScope: selected})
	require.NoError(t, err)
	require.Len(t, out.Items, 1)
	require.Equal(t, secondOutlet.LinkID, out.Items[0].LinkID)

	out, err = f.uc.List(f.ctx, linkuc.ListInput{ExternalMerchantID: f.merchant, OutletScope: model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets}})
	require.NoError(t, err)
	require.NotNil(t, out.Items)
	require.Empty(t, out.Items)
}

func TestPostgreSQLPaymentLinkRootSerializesDifferentVersions(t *testing.T) {
	f := setupPGLinkFixture(t)
	input := f.seedOutlet(t, "source")
	root, err := f.uc.Create(f.ctx, input)
	require.NoError(t, err)
	zero := time.Duration(0)
	v2, err := f.uc.Rotate(f.ctx, linkuc.RotateInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope,
		LinkID: root.LinkID, GracePeriod: &zero, IdempotencyKey: "first",
	})
	require.NoError(t, err)

	independent := input
	independent.IdempotencyKey = "same-merchant-independent-root"
	separate, err := f.uc.Create(f.ctx, independent)
	require.NoError(t, err)

	pid, release := f.hold(t,
		"SELECT pg_backend_pid() FROM merchant_payment_links WHERE id = $1 FOR UPDATE",
		root.RootLinkID,
	)
	defer release()

	type rotation struct {
		issued linkuc.RotateOutput
		err    error
	}
	results := make(chan rotation, 2)
	for _, source := range []model.MerchantPaymentLinkID{root.LinkID, v2.LinkID} {
		go func(id model.MerchantPaymentLinkID) {
			out, err := f.uc.Rotate(f.ctx, linkuc.RotateInput{
				ExternalMerchantID: f.merchant, OutletScope: input.OutletScope,
				LinkID: id, GracePeriod: &zero, IdempotencyKey: "same-key",
			})
			results <- rotation{issued: out, err: err}
		}(source)
	}

	f.waitForBlocked(t, pid, "FROM merchant_payment_links", 2)
	unblocked, err := f.uc.Rotate(f.ctx, linkuc.RotateInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope,
		LinkID: separate.LinkID, GracePeriod: &zero, IdempotencyKey: "same-key",
	})
	require.NoError(t, err)
	require.Equal(t, separate.RootLinkID, unblocked.RootLinkID)
	release()

	first, second := <-results, <-results
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.Equal(t, first.issued.LinkID, second.issued.LinkID)
	require.Equal(t, first.issued.PublicToken, second.issued.PublicToken)
	require.NotEqual(t, first.issued.Replayed, second.issued.Replayed)

	active := 0
	err = f.pool.QueryRow(
		f.ctx,
		"SELECT count(*) FROM merchant_payment_links WHERE root_link_id = $1 AND status = 'active'",
		root.RootLinkID,
	).Scan(&active)
	require.NoError(t, err)
	require.Equal(t, 1, active)
}

func TestPostgreSQLPaymentLinkConcurrentSameKeyRotatesOnce(t *testing.T) {
	f := setupPGLinkFixture(t)
	source := f.seedOutlet(t, "same-key-source")
	root, err := f.uc.Create(f.ctx, source)
	require.NoError(t, err)

	input := linkuc.RotateInput{
		ExternalMerchantID: f.merchant,
		OutletScope:        source.OutletScope,
		LinkID:             root.LinkID,
		IdempotencyKey:     "concurrent-rotation",
	}

	pid, release := f.hold(
		t,
		"SELECT pg_backend_pid() FROM merchant_payment_links WHERE id = $1 FOR UPDATE",
		root.RootLinkID,
	)
	defer release()

	const workers = 5 // Leave connections for the lock holder and observer.

	type rotation struct {
		out linkuc.RotateOutput
		err error
	}

	results := make(chan rotation, workers)
	for range workers {
		go func() {
			out, err := f.uc.Rotate(f.ctx, input)
			results <- rotation{out: out, err: err}
		}()
	}

	f.waitForBlocked(t, pid, "FROM merchant_payment_links", workers)
	release()

	issued := 0
	var expected linkuc.RotateOutput
	for i := range workers {
		result := <-results
		require.NoError(t, result.err)

		out := result.out
		if !out.Replayed {
			issued++
		}

		// Compare instants, not the location attached by the database driver.
		out.Replayed = false
		out.ValidFrom = out.ValidFrom.UTC()
		out.ExpiresAt = out.ExpiresAt.UTC()
		require.NotNil(t, out.Retiring)
		retiring := *out.Retiring
		retiring.ValidUntil = retiring.ValidUntil.UTC()
		out.Retiring = &retiring
		if i == 0 {
			expected = out
		}

		require.Equal(t, expected, out)
	}

	require.Equal(t, 1, issued)
	require.Equal(t, root.RootLinkID, expected.RootLinkID)
	require.NotEqual(t, root.LinkID, expected.LinkID)
	require.NotEqual(t, root.PublicToken, expected.PublicToken)
	require.NotEmpty(t, expected.PublicToken)
	require.Equal(t, int64(2), expected.Version)
	require.Equal(t, model.ActiveMerchantPaymentLinkStatus, expected.Status)
	require.NotNil(t, expected.Retiring)
	require.Equal(t, root.LinkID, expected.Retiring.LinkID)
	require.Equal(t, int64(1), expected.Retiring.Version)
	require.True(t, expected.Retiring.ValidUntil.Equal(f.now.Add(time.Hour)))

	changedGrace := 2 * time.Hour
	input.GracePeriod = &changedGrace
	_, err = f.uc.Rotate(f.ctx, input)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "changed grace must conflict: %v", err)

	var versions, active, retiring int
	err = f.pool.QueryRow(
		f.ctx,
		`SELECT count(*), count(*) FILTER (WHERE id = $2 AND version = 2 AND status = 'active'),
			count(*) FILTER (WHERE id = $3 AND version = 1 AND status = 'retiring' AND valid_until = $4)
		FROM merchant_payment_links WHERE root_link_id = $1`,
		root.RootLinkID,
		expected.LinkID,
		root.LinkID,
		expected.Retiring.ValidUntil,
	).Scan(&versions, &active, &retiring)
	require.NoError(t, err)
	require.Equal(t, 2, versions)
	require.Equal(t, 1, active)
	require.Equal(t, 1, retiring)

	var deliveries, consumed int
	err = f.pool.QueryRow(
		f.ctx,
		`SELECT count(*), count(*) FILTER (WHERE link_id = $2 AND consumed_at IS NOT NULL)
		FROM merchant_payment_link_issuance_deliveries
		WHERE root_link_id = $1 AND idempotency_key LIKE 'rotate:%'`,
		root.RootLinkID,
		expected.LinkID,
	).Scan(&deliveries, &consumed)
	require.NoError(t, err)
	require.Equal(t, 1, deliveries)
	require.Equal(t, 1, consumed)
}

func TestPostgreSQLPaymentLinkExpiryAndRevokeShareRootFence(t *testing.T) {
	f := setupPGLinkFixture(t)
	input := f.seedOutlet(t, "expire-source")
	root, err := f.uc.Create(f.ctx, input)
	require.NoError(t, err)
	current, err := f.uc.Rotate(f.ctx, linkuc.RotateInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope,
		LinkID: root.LinkID, IdempotencyKey: "retire",
	})
	require.NoError(t, err)
	f.clk.offset.Store(int64(time.Hour))

	pid, release := f.hold(t,
		"SELECT pg_backend_pid() FROM merchant_payment_links WHERE id = $1 FOR UPDATE",
		root.RootLinkID,
	)
	defer release()

	type revocation struct {
		result linkuc.RevokeOutput
		err    error
	}
	results := make(chan revocation, 2)
	for _, source := range []model.MerchantPaymentLinkID{root.LinkID, current.LinkID} {
		go func(id model.MerchantPaymentLinkID) {
			out, err := f.uc.Revoke(f.ctx, linkuc.RevokeInput{
				ExternalMerchantID: f.merchant, OutletScope: input.OutletScope, LinkID: id,
			})
			results <- revocation{result: out, err: err}
		}(source)
	}

	f.waitForBlocked(t, pid, "FROM merchant_payment_links", 2)
	expired, err := f.uc.ExpireDue(f.ctx, linkuc.ExpireDueInput{Limit: 2})
	require.NoError(t, err)
	require.Zero(t, expired.ExpiredCount)
	release()
	a, b := <-results, <-results
	require.NoError(t, a.err)
	require.NoError(t, b.err)
	require.Equal(t, a.result, b.result)
	require.Len(t, a.result.RevokedIDs, 2)
	expired, err = f.uc.ExpireDue(f.ctx, linkuc.ExpireDueInput{Limit: 2})
	require.NoError(t, err)
	require.Zero(t, expired.ExpiredCount)

	_, err = f.uc.Rotate(f.ctx, linkuc.RotateInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope,
		LinkID: current.LinkID, IdempotencyKey: "no-resurrection",
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "got %v", err)
}

type movingLinkClock struct {
	clock.Clock
	offset atomic.Int64
}

func (c *movingLinkClock) Now() time.Time {
	return c.Clock.Now().Add(time.Duration(c.offset.Load()))
}

func TestPostgreSQLPaymentLinkRotateReadsGraceAfterRootWait(t *testing.T) {
	f := setupPGLinkFixture(t)
	input := f.seedOutlet(t, "grace-source")
	root, err := f.uc.Create(f.ctx, input)
	require.NoError(t, err)
	previous, err := f.uc.Rotate(f.ctx, linkuc.RotateInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope,
		LinkID: root.LinkID, IdempotencyKey: "retire-before-wait",
	})
	require.NoError(t, err)
	require.NotNil(t, previous.Retiring)
	f.clk.offset.Store(int64(time.Hour - time.Second))

	pid, release := f.hold(
		t,
		"SELECT pg_backend_pid() FROM merchant_payment_links WHERE id = $1 FOR UPDATE",
		root.RootLinkID,
	)
	defer release()

	type rotation struct {
		issued linkuc.RotateOutput
		err    error
	}
	rotations := make(chan rotation, 1)
	go func() {
		out, err := f.uc.Rotate(f.ctx, linkuc.RotateInput{
			ExternalMerchantID: f.merchant, OutletScope: input.OutletScope,
			LinkID: previous.LinkID, IdempotencyKey: "grace-after-wait",
		})
		rotations <- rotation{issued: out, err: err}
	}()
	f.waitForBlocked(t, pid, "FROM merchant_payment_links", 1)

	f.clk.offset.Store(int64(time.Hour))
	due, err := f.uc.ExpireDue(f.ctx, linkuc.ExpireDueInput{})
	require.NoError(t, err)
	require.Zero(t, due.ExpiredCount)

	type revocation struct {
		result linkuc.RevokeOutput
		err    error
	}
	revocations := make(chan revocation, 1)
	go func() {
		out, err := f.uc.Revoke(f.ctx, linkuc.RevokeInput{
			ExternalMerchantID: f.merchant, OutletScope: input.OutletScope, LinkID: root.LinkID,
		})
		revocations <- revocation{result: out, err: err}
	}()
	f.waitForBlocked(t, pid, "FROM merchant_payment_links", 2)
	release()

	rotated, revoked := <-rotations, <-revocations
	require.NoError(t, rotated.err)
	require.NoError(t, revoked.err)
	require.Equal(t, int64(3), rotated.issued.Version)
	require.True(t, rotated.issued.ValidFrom.Equal(f.now.Add(time.Hour)), "decision uses the post-lock instant")
	require.Equal(t, []model.MerchantPaymentLinkID{previous.LinkID, rotated.issued.LinkID}, revoked.result.RevokedIDs)
	out, err := f.uc.History(f.ctx, linkuc.HistoryInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope, LinkID: root.LinkID,
	})
	require.NoError(t, err)
	require.Len(t, out.Items, 3)
	require.Equal(t, model.ExpiredMerchantPaymentLinkStatus, out.Items[2].Status)
	require.False(t, out.Items[2].LifecycleUsable)
}

func TestPostgreSQLPaymentLinkPreservesAttributionAndTerminalVersions(t *testing.T) {
	f := setupPGLinkFixture(t)
	input := f.seedOutlet(t, "chain")
	owner, err := f.uc.Create(f.ctx, input)
	require.NoError(t, err)
	separate, err := f.uc.Create(f.ctx, f.seedOutlet(t, "other-outlet"))
	require.NoError(t, err)

	const insertSuccessor = `
INSERT INTO merchant_payment_links(
	merchant_profile_id, merchant_outlet_id,
	external_merchant_id, external_outlet_id,
	public_token, root_link_id, previous_link_id, version, status, valid_from
)
SELECT merchant_profile_id, merchant_outlet_id,
	external_merchant_id, external_outlet_id,
	gen_random_uuid()::text, $2, $2, $3, 'revoked', valid_from
FROM merchant_payment_links WHERE id = $1`
	_, err = f.pool.Exec(
		f.ctx,
		insertSuccessor,
		separate.LinkID,
		owner.LinkID,
		2,
	)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "fk_merchant_payment_links_root", pgErr.ConstraintName)

	_, err = f.pool.Exec(
		f.ctx,
		insertSuccessor,
		owner.LinkID,
		owner.LinkID,
		3,
	)
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "fk_merchant_payment_links_previous", pgErr.ConstraintName)

	_, err = f.uc.Revoke(f.ctx, linkuc.RevokeInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope, LinkID: owner.LinkID,
	})
	require.NoError(t, err)
	_, err = f.pool.Exec(
		f.ctx,
		"UPDATE merchant_payment_links SET status = 'active' WHERE id = $1",
		owner.LinkID,
	)
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "23514", pgErr.Code)
	view, err := f.uc.Get(f.ctx, linkuc.GetInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope, LinkID: owner.LinkID,
	})
	require.NoError(t, err)
	require.Equal(t, model.RevokedMerchantPaymentLinkStatus, view.Link.Status)
}

func TestPostgreSQLPaymentLinkPublicProjectionRejectsNewerObservedOutlet(t *testing.T) {
	f := setupPGLinkFixture(t)
	input := f.seedOutlet(t, "outlet-observation-floor")
	_, err := f.pool.Exec(
		f.ctx,
		"UPDATE merchant_profiles SET aggregate_version=1, commercial_status='ACTIVE' WHERE id=$1",
		f.profile,
	)
	require.NoError(t, err)
	_, err = f.pool.Exec(
		f.ctx,
		"UPDATE merchant_outlets SET aggregate_version=1, commercial_status='ACTIVE' WHERE external_outlet_id=$1",
		input.ExternalOutletID,
	)
	require.NoError(t, err)

	created, err := f.uc.Create(f.ctx, input)
	require.NoError(t, err)
	resolve := linkuc.ResolvePublicInput{PublicToken: created.PublicToken}
	visible, err := f.uc.ResolvePublic(f.ctx, resolve)
	require.NoError(t, err)
	require.Equal(t, input.ExternalOutletID, visible.ExternalOutletID)

	// A later Reference reply may be observed before projection refresh finishes.
	_, err = f.pool.Exec(
		f.ctx,
		"UPDATE merchant_reference_versions SET version=2 WHERE aggregate_kind='outlet' AND aggregate_id=$1",
		input.ExternalOutletID,
	)
	require.NoError(t, err)

	_, err = f.uc.ResolvePublic(f.ctx, resolve)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "got %v", err)

	input.IdempotencyKey = "after-newer-outlet-observation"
	newLink, err := f.uc.Create(f.ctx, input)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable), "got %v", err)
	require.Empty(t, newLink.PublicToken)

	// Historical attribution is not conditioned on present sales eligibility.
	historical, err := f.uc.LoadHistoricalByPublicToken(f.ctx, resolve.PublicToken)
	require.NoError(t, err)
	require.Equal(t, created.LinkID, historical.ID)
	require.Equal(t, input.ExternalOutletID, historical.ExternalOutletID)
}

func TestPostgreSQLPaymentLinkRotationGraceWindowsAndRevoke(t *testing.T) {
	f := setupPGLinkFixture(t)
	input := f.seedOutlet(t, "grace-windows")
	root, err := f.uc.Create(f.ctx, input)
	require.NoError(t, err)

	zero := time.Duration(0)
	immediate, err := f.uc.Rotate(f.ctx, linkuc.RotateInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope,
		LinkID: root.LinkID, GracePeriod: &zero, IdempotencyKey: "zero-grace",
	})
	require.NoError(t, err)
	require.Nil(t, immediate.Retiring)
	_, err = f.uc.LoadUsableByPublicToken(f.ctx, root.PublicToken)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	grace := 30 * time.Minute
	rotated, err := f.uc.Rotate(f.ctx, linkuc.RotateInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope,
		LinkID: immediate.LinkID, GracePeriod: &grace, IdempotencyKey: "explicit-grace",
	})
	require.NoError(t, err)
	require.NotNil(t, rotated.Retiring)
	require.Equal(t, f.now.Add(grace), rotated.Retiring.ValidUntil)

	usable, err := f.uc.LoadUsableByPublicToken(f.ctx, immediate.PublicToken)
	require.NoError(t, err)
	require.Equal(t, immediate.LinkID, usable.ID)

	f.clk.offset.Store(int64(grace - time.Second))
	usable, err = f.uc.LoadUsableByPublicToken(f.ctx, immediate.PublicToken)
	require.NoError(t, err)
	require.Equal(t, immediate.LinkID, usable.ID)

	replayed, err := f.uc.Rotate(f.ctx, linkuc.RotateInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope,
		LinkID: immediate.LinkID, GracePeriod: &grace, IdempotencyKey: "explicit-grace",
	})
	require.NoError(t, err)
	require.True(t, replayed.Replayed)
	require.Equal(t, rotated.PublicToken, replayed.PublicToken)

	revoked, err := f.uc.Revoke(f.ctx, linkuc.RevokeInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope, LinkID: rotated.LinkID,
	})
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(revoked.RevokedIDs), 2)
	_, err = f.uc.LoadUsableByPublicToken(f.ctx, immediate.PublicToken)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
	_, err = f.uc.LoadUsableByPublicToken(f.ctx, rotated.PublicToken)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	historical, err := f.uc.LoadHistoricalByPublicToken(f.ctx, immediate.PublicToken)
	require.NoError(t, err)
	require.Equal(t, immediate.LinkID, historical.ID)
}

func TestPostgreSQLPaymentLinkDefaultGraceExpiresAtDeadline(t *testing.T) {
	f := setupPGLinkFixture(t)
	input := f.seedOutlet(t, "default-grace")
	root, err := f.uc.Create(f.ctx, input)
	require.NoError(t, err)
	rotated, err := f.uc.Rotate(f.ctx, linkuc.RotateInput{
		ExternalMerchantID: f.merchant, OutletScope: input.OutletScope,
		LinkID: root.LinkID, IdempotencyKey: "default-grace",
	})
	require.NoError(t, err)
	require.NotNil(t, rotated.Retiring)
	require.Equal(t, f.now.Add(time.Hour), rotated.Retiring.ValidUntil)

	f.clk.offset.Store(int64(time.Hour - time.Second))
	_, err = f.uc.LoadUsableByPublicToken(f.ctx, root.PublicToken)
	require.NoError(t, err)

	f.clk.offset.Store(int64(time.Hour))
	_, err = f.uc.LoadUsableByPublicToken(f.ctx, root.PublicToken)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	historical, err := f.uc.LoadHistoricalByPublicToken(f.ctx, root.PublicToken)
	require.NoError(t, err)
	require.Equal(t, root.LinkID, historical.ID)
}
