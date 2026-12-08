//go:build development && integration

package commandreceiptrp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	initialv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit/v1"
	initialv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit/v3"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/creditallocationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financingplanuc"
)

func runtimePool(t *testing.T) (context.Context, *postgres.Pool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	dsn := os.Getenv("COLLECTIONS_RUNTIME_TEST_URL")
	require.NotEmpty(t, dsn, "run against a disposable PostgreSQL runtime fixture")
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	ip := net.ParseIP(cfg.ConnConfig.Host)
	require.True(t, cfg.ConnConfig.Host == "localhost" || ip != nil && ip.IsLoopback(), "only a local disposable PostgreSQL test server is permitted")
	require.Equal(t, "bnpl", cfg.ConnConfig.User, "exercise production-style limited runtime grants")
	cfg.MaxConns = 8

	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	return ctx, pool
}

func TestReceiptRuntimePrivilegeIsAppendOnly(t *testing.T) {
	ctx, pool := runtimePool(t)
	var selectAllowed, insertAllowed, updateAllowed, deleteAllowed, truncateAllowed bool
	err := pool.QueryRow(ctx, `SELECT has_table_privilege('admin_command_receipts','SELECT'),
		has_table_privilege('admin_command_receipts','INSERT'),has_table_privilege('admin_command_receipts','UPDATE'),
		has_table_privilege('admin_command_receipts','DELETE'),has_table_privilege('admin_command_receipts','TRUNCATE')`).
		Scan(
			&selectAllowed,
			&insertAllowed,
			&updateAllowed,
			&deleteAllowed,
			&truncateAllowed,
		)
	require.NoError(t, err)
	require.True(t, selectAllowed && insertAllowed)
	require.False(t, updateAllowed || deleteAllowed || truncateAllowed)
}

func TestFinancingCommandReceiptSerializesSameUUIDAndPreservesPreviousActivation(t *testing.T) {
	ctx, pool := runtimePool(t)
	clock := adapterclock.NewFixed(time.Date(
		2026,
		12,
		8,
		0,
		0,
		0,
		0,
		time.UTC,
	), time.UTC)
	first, err := financingplanuc.New(pool, financingplanrp.New(), clock, commandreceiptrp.New())
	require.NoError(t, err)
	second, err := financingplanuc.New(pool, financingplanrp.New(), clock, commandreceiptrp.New())
	require.NoError(t, err)

	create := financingplanuc.CreatePlanInput{
		CommandID: uuid.New(), Actor: model.SubjectID(uuid.New()), Code: "receipts_" + suffix(),
		Name: "Command receipt fixture", CreditKind: model.PayInInstallmentsCreditKind,
	}
	type result struct {
		plan model.FinancingPlan
		err  error
	}
	start := make(chan struct{})
	done := make(chan result, 2)
	for _, service := range []*financingplanuc.UseCase{first, second} {
		go func() {
			<-start

			plan, e := service.CreatePlan(ctx, create)
			done <- result{plan, e}
		}()
	}

	close(start)
	a, b := <-done, <-done
	require.NoError(t, a.err)
	require.NoError(t, b.err)
	equalJSON(t, a.plan, b.plan)

	publishVersion := func(count int) model.FinancingPlanVersion {
		t.Helper()

		draft, err := first.CreateVersion(ctx, financingplanuc.CreateVersionInput{
			CommandID: uuid.New(), Actor: create.Actor, PlanID: a.plan.ID, InstallmentCount: count,
		})
		require.NoError(t, err)
		input := financingplanuc.PublishVersionInput{CommandID: uuid.New(), Actor: create.Actor, PlanID: a.plan.ID, VersionID: draft.ID}
		published, err := first.PublishVersion(ctx, input)
		require.NoError(t, err)
		replayed, err := second.PublishVersion(ctx, input)
		require.NoError(t, err)
		require.Equal(t, published.ID, replayed.ID)
		equalJSON(t, published.PublishedAt, replayed.PublishedAt)
		require.JSONEq(t, string(published.ScheduleJSON), string(replayed.ScheduleJSON))
		return published
	}
	v1, v2 := publishVersion(3), publishVersion(4)
	firstActivate := financingplanuc.ActivatePlanInput{CommandID: uuid.New(), Actor: create.Actor, PlanID: a.plan.ID, VersionID: v1.ID}
	activeV1, err := first.ActivatePlan(ctx, firstActivate)
	require.NoError(t, err)
	activeV2, err := second.ActivatePlan(ctx, financingplanuc.ActivatePlanInput{
		CommandID: uuid.New(), Actor: create.Actor, PlanID: a.plan.ID, VersionID: v2.ID,
	})
	require.NoError(t, err)
	delayed, err := second.ActivatePlan(ctx, firstActivate)
	require.NoError(t, err)
	equalJSON(t, activeV1, delayed)
	current, err := first.Get(ctx, a.plan.ID)
	require.NoError(t, err)
	require.Equal(t, activeV2.CurrentVersion, current.Plan.CurrentVersion)
}

func TestEligibilityBatchReplayPreservesGroupHistoryAndAppendOnlyAudit(t *testing.T) {
	ctx, pool := runtimePool(t)
	ctx = trace.WithTraceID(trace.WithCorrelationID(ctx, uuid.NewString()), strings.Repeat("a", 32))
	clock := adapterclock.NewFixed(time.Date(
		2026,
		12,
		8,
		0,
		0,
		0,
		0,
		time.UTC,
	), time.UTC)
	destination := "receipt-audit-" + suffix()
	uc, err := creditallocationuc.New(
		pool,
		creditallocationrp.New(),
		clock,
		initialv1.New(),
		initialv3.New(),
		outboxrp.New(),
		uuidgen.New(),
		destination,
		1000,
		commandreceiptrp.New(),
	)
	require.NoError(t, err)

	actor, g1, g2 := uuid.NewString(), "receipt_primary_"+suffix(), "receipt_secondary_"+suffix()
	groupCommand := uuid.New()
	createdGroup, err := uc.PutGroup(
		ctx,
		groupCommand,
		g1,
		"Primary",
		true,
		actor,
	)
	require.NoError(t, err)
	_, err = uc.PutGroup(
		ctx,
		uuid.New(),
		g1,
		"Secondary label",
		true,
		actor,
	)
	require.NoError(t, err)
	replayedGroup, err := uc.PutGroup(
		ctx,
		groupCommand,
		g1,
		"Primary",
		true,
		actor,
	)
	require.NoError(t, err)
	equalJSON(t, createdGroup, replayedGroup)
	_, err = uc.PutGroup(
		ctx,
		uuid.New(),
		g2,
		"Secondary",
		true,
		actor,
	)
	require.NoError(t, err)

	rows := make([]creditallocationuc.EligibilityInput, 1000)
	for i := range rows {
		rows[i] = creditallocationuc.EligibilityInput{
			// Two distinct aliases per person exercise the documented import.
			NationalCode: fmt.Sprintf("%010d", 3000000000+i/2),
			MobileE164:   fmt.Sprintf("+98918%07d", 1000000+i),
			GroupCode:    &g1,
		}
	}

	command := uuid.New()
	start := time.Now()
	original, err := uc.ImportEligibility(ctx, command, rows, actor)
	require.NoError(t, err)
	t.Logf("1000-row / 500-person eligibility import committed in %s", time.Since(start))
	require.Len(t, original, 1000)
	require.Equal(t, original[0], original[1])

	change := rows[0]
	change.GroupCode = &g2
	_, err = uc.PutEligibility(ctx, uuid.New(), change, actor)
	require.NoError(t, err)
	change.GroupCode = nil
	_, err = uc.PutEligibility(ctx, uuid.New(), change, actor)
	require.NoError(t, err)
	firstReplay, err := uc.ImportEligibility(ctx, command, rows, actor)
	require.NoError(t, err)
	equalJSON(t, original, firstReplay)
	view, err := uc.GetEligibility(ctx, original[0].ID)
	require.NoError(t, err)
	require.Nil(t, view.Membership.GroupCode)
	require.Equal(t, int64(3), view.Membership.Version)
	require.Len(t, view.Mobiles, 2)

	changed := append([]creditallocationuc.EligibilityInput(nil), rows...)
	changed[0].GroupCode = &g2
	_, err = uc.ImportEligibility(ctx, command, changed, actor)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "same command cannot authorize a different batch")
	var auditCount int
	err = pool.QueryRow(ctx, "SELECT count(*) FROM integration_outbox WHERE destination=$1", destination).Scan(&auditCount)
	require.NoError(t, err)
	// Three group writes, one event per imported row and two membership writes,
	// with none appended during either replay.
	require.Equal(t, 1005, auditCount)
}

func suffix() string { return strings.ReplaceAll(uuid.NewString(), "-", "")[:12] }

func equalJSON(t *testing.T, want, got any) {
	t.Helper()

	wantJSON, err := json.Marshal(want)
	require.NoError(t, err)
	gotJSON, err := json.Marshal(got)
	require.NoError(t, err)
	require.JSONEq(t, string(wantJSON), string(gotJSON))
}

func TestEligibilityBatchRollbackHasNeitherFirstRowNorReceipt(t *testing.T) {
	ctx, pool := runtimePool(t)
	ctx = trace.WithTraceID(trace.WithCorrelationID(ctx, uuid.NewString()), strings.Repeat("b", 32))
	clock := adapterclock.NewFixed(time.Date(
		2026,
		12,
		8,
		0,
		0,
		0,
		0,
		time.UTC,
	), time.UTC)
	destination := "receipt-rollback-" + suffix()
	uc, err := creditallocationuc.New(
		pool,
		creditallocationrp.New(),
		clock,
		initialv1.New(),
		initialv3.New(),
		outboxrp.New(),
		uuidgen.New(),
		destination,
		1000,
		commandreceiptrp.New(),
	)
	require.NoError(t, err)

	actor, missingGroup := uuid.NewString(), "receipt_missing_"+suffix()
	command := uuid.New()
	rows := []creditallocationuc.EligibilityInput{
		{NationalCode: "7520000001", MobileE164: "+989180000001"},
		{NationalCode: "7520000002", MobileE164: "+989180000002", GroupCode: &missingGroup},
	}

	_, err = uc.ImportEligibility(ctx, command, rows, actor)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
	var entries, audit, receipts int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM credit_eligibility_entries WHERE national_code IN ($1,$2)",
		rows[0].NationalCode, rows[1].NationalCode).Scan(&entries))
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM integration_outbox WHERE destination=$1", destination).Scan(&audit))
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM admin_command_receipts WHERE command_id=$1", command).Scan(&receipts))
	require.Zero(t, entries)
	require.Zero(t, audit)
	require.Zero(t, receipts)

	_, err = uc.PutGroup(
		ctx,
		uuid.New(),
		missingGroup,
		"Temporarily absent group",
		true,
		actor,
	)
	require.NoError(t, err)
	accepted, err := uc.ImportEligibility(ctx, command, rows, actor)
	require.NoError(t, err)
	require.Len(t, accepted, 2)
}
