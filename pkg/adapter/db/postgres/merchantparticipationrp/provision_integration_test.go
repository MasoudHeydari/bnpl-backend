//go:build development && integration

package merchantparticipationrp_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/inboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantparticipationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantprovisioninguc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
	"github.com/stretchr/testify/require"
)

type merchantClient struct {
	reference      merchant.Reference
	readCount      int
	unavailable    bool
	conflictReport bool
	reports        []merchant.Progress
}

func (f *merchantClient) GetParticipation(context.Context, model.MerchantParticipationRequestID) (merchant.Reference, error) {
	f.readCount++
	if f.unavailable {
		return merchant.Reference{}, errors.New("synthetic outage")
	}

	return f.reference, nil
}

func (f *merchantClient) ReportProgress(_ context.Context, p merchant.Progress) (merchant.Snapshot, error) {
	f.reports = append(f.reports, p)
	if f.unavailable {
		return merchant.Snapshot{}, errors.New("synthetic timeout")
	}

	if f.conflictReport {
		return merchant.Snapshot{}, merchant.ErrDeclarationRevisionConflict
	}

	return merchant.Snapshot{
		RequestID:           p.RequestID,
		BusinessLine:        "bnpl",
		Status:              p.Status,
		DeclarationRevision: p.DeclarationRevision,
		Issues:              p.Issues,
		OwnerVersion:        p.OwnerVersion,
		AccountReference:    p.AccountReference,
	}, nil
}

func openParticipationSchema(t *testing.T) (context.Context, *postgres.Pool) {
	t.Helper()
	dsn := os.Getenv("COLLECTIONS_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "dedicated disposable PostgreSQL is required")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	schema := "merchant_participation_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		pool.Close()
		cancel()
	})
	_, err = pool.Pool.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	ddl, err := os.ReadFile("../migrationsrp/000_schema.sql")
	require.NoError(t, err)
	baseline := strings.SplitN(string(ddl), "-- MANAGED DATABASE PERMISSIONS: canonical initial grants (pre-release)", 2)[0]
	baseline = strings.ReplaceAll(baseline, "SET search_path TO bnpl;", "SET search_path TO "+schema+";")
	baseline = strings.ReplaceAll(baseline, "bnpl.", schema+".")
	baseline = strings.ReplaceAll(baseline, "SET search_path = bnpl, pg_temp", "SET search_path = "+schema+", pg_temp")
	baseline = strings.ReplaceAll(baseline, "pg_catalog, bnpl", "pg_catalog, "+schema)
	_, err = pool.Pool.Exec(ctx, baseline)
	require.NoError(t, err)
	return ctx, pool
}

func TestProvisionReplayAndDurableCallback(t *testing.T) {
	dsn := os.Getenv("COLLECTIONS_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "dedicated disposable PostgreSQL is required")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	schema := "merchant_participation_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	_, err = pool.Pool.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	defer pool.Pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	ddl, err := os.ReadFile("../migrationsrp/000_schema.sql")
	require.NoError(t, err)
	baseline := strings.SplitN(string(ddl), "-- MANAGED DATABASE PERMISSIONS: canonical initial grants (pre-release)", 2)[0]
	baseline = strings.ReplaceAll(baseline, "SET search_path TO bnpl;", "SET search_path TO "+schema+";")
	baseline = strings.ReplaceAll(baseline, "bnpl.", schema+".")
	baseline = strings.ReplaceAll(baseline, "SET search_path = bnpl, pg_temp", "SET search_path = "+schema+", pg_temp")
	baseline = strings.ReplaceAll(baseline, "pg_catalog, bnpl", "pg_catalog, "+schema)
	_, err = pool.Pool.Exec(ctx, baseline)
	require.NoError(t, err)
	mid := model.ExternalMerchantID(uuid.New())
	rid := model.MerchantParticipationRequestID(uuid.New())
	aid := model.MerchantApplicationID(uuid.New())
	client := &merchantClient{reference: merchant.Reference{
		MerchantID:            mid,
		ApplicationID:         aid,
		Status:                "REQUESTED",
		DeclarationRevision:   1,
		RequestID:             rid,
		BusinessLine:          "bnpl",
		TradeName:             "Synthetic store",
		BaseApplicationStatus: "APPROVED",
		SelfDeclaration: &model.MerchantSelfDeclaration{
			MaxAmountMinor:  370_000_000,
			Currency:        model.IRRCurrency,
			MaxTenureMonths: 7,
		},
	}}
	clk := adapterclock.NewFixed(time.Date(
		2026,
		11,
		28,
		8,
		30,
		0,
		0,
		time.UTC,
	), time.UTC)
	makeUC := func() *merchantprovisioninguc.UseCase {
		uc, e := merchantprovisioninguc.New(
			pool,
			inboxrp.New(),
			merchantparticipationrp.New(),
			merchantprofilerp.New(),
			client,
			&clk,
			uuidgen.New(),
			lognoop.New(),
			metricsnoop.New(),
		)
		require.NoError(t, e)
		require.NoError(t, uc.WithManagedPolicies(managedpolicyfixture.NewRuntime(
			t,
			&clk,
			managedpolicyfixture.WithMerchantProvisioning(),
		)))
		return uc
	}
	input := merchantprovisioninguc.Input{
		MerchantID:          mid,
		RequestID:           rid,
		ApplicationID:       aid,
		DeclarationRevision: 1,
		Event: model.InboxEvent{
			EventID:            uuid.NewString(),
			EventType:          "merchant_business_line_participation_requested",
			EventVersion:       "1",
			SourceService:      "merchant_service",
			Payload:            []byte(`{}`),
			PayloadFingerprint: "sha256:" + strings.Repeat("a", 64),
			ConsumerName:       "merchant_participation",
		},
	}
	uc := makeUC()
	declaration := *client.reference.SelfDeclaration
	invalid := declaration
	invalid.MaxTenureMonths = 13
	client.reference.SelfDeclaration = &invalid
	require.NoError(t, uc.Process(ctx, input))
	var accountCount int
	err = pool.Pool.QueryRow(ctx, `SELECT count(*) FROM merchant_profiles`).Scan(&accountCount)
	require.NoError(t, err)
	require.Zero(t, accountCount)
	require.NoError(t, uc.DeliverDue(ctx))
	require.Len(t, client.reports, 1)
	require.Equal(t, model.MerchantParticipationChangesRequested, client.reports[0].Status)
	require.Equal(t, int64(1), client.reports[0].OwnerVersion)
	require.NotEmpty(t, client.reports[0].Issues)

	client.reference.SelfDeclaration = &declaration
	client.reference.DeclarationRevision = 2
	client.reference.OwnerVersion = 1
	corrected := input
	corrected.DeclarationRevision = 2
	corrected.Event.EventID = uuid.NewString()
	corrected.Event.PayloadFingerprint = "sha256:" + strings.Repeat("b", 64)
	require.NoError(t, uc.Process(ctx, corrected))
	client.unavailable = true
	require.NoError(t, uc.Process(ctx, corrected))
	changed := corrected
	changed.Event.PayloadFingerprint = "sha256:" + strings.Repeat("c", 64)
	require.ErrorIs(t, uc.Process(ctx, changed), merchantprovisioninguc.ErrConflict)
	replay := input
	replay.Event.EventID = uuid.NewString()
	require.NoError(t, uc.Process(ctx, replay))
	require.Equal(t, 2, client.readCount)
	var accounts, requests, terminals int
	err = pool.Pool.QueryRow(ctx, `
SELECT
    (SELECT count(*) FROM merchant_profiles),
    (SELECT count(*) FROM merchant_participation_requests),
    (SELECT count(*) FROM merchant_terminals)
`).Scan(&accounts, &requests, &terminals)
	require.NoError(t, err)
	require.Equal(t, 1, accounts)
	require.Equal(t, 1, requests)
	require.Zero(t, terminals)
	var maxAmountMinor int64
	var maxTenureMonths int
	err = pool.Pool.QueryRow(ctx, `
SELECT max_amount_minor, max_tenure_months
FROM merchant_profiles
WHERE external_merchant_id = $1
`, mid).Scan(&maxAmountMinor, &maxTenureMonths)
	require.NoError(t, err)
	require.Equal(t, int64(370_000_000), maxAmountMinor)
	require.Equal(t, 7, maxTenureMonths)
	require.NoError(t, uc.DeliverDue(ctx))
	require.Len(t, client.reports, 2)
	// Construct a new use case to simulate a process restart and retry the same immutable result.
	clk.Time = clk.Time.Add(time.Minute)
	client.unavailable = false
	require.NoError(t, makeUC().DeliverDue(ctx))
	require.Len(t, client.reports, 4)
	require.Equal(t, client.reports[1], client.reports[2])
	require.Equal(t, model.MerchantParticipationProvisioning, client.reports[2].Status)
	require.Equal(t, int64(2), client.reports[2].OwnerVersion)
	require.Equal(t, model.MerchantParticipationReady, client.reports[3].Status)
	require.Equal(t, int64(3), client.reports[3].OwnerVersion)
	var status string
	err = pool.Pool.QueryRow(ctx, `SELECT delivery_status FROM merchant_participation_progress_deliveries WHERE request_id=$1 AND owner_version=3`, rid).Scan(&status)
	require.NoError(t, err)
	require.Equal(t, "delivered", status)

	// A new request must not silently overwrite an existing account's limits.
	newRequest := input
	newRequest.RequestID = model.MerchantParticipationRequestID(uuid.New())
	newRequest.Event.EventID = uuid.NewString()
	client.reference.RequestID = newRequest.RequestID
	client.reference.OwnerVersion = 0
	client.reference.DeclarationRevision = 1
	differentDeclaration := declaration
	differentDeclaration.MaxAmountMinor++
	client.reference.SelfDeclaration = &differentDeclaration
	require.ErrorIs(t, uc.Process(ctx, newRequest), merchantprovisioninguc.ErrConflict)
	err = pool.Pool.QueryRow(ctx, `SELECT max_amount_minor FROM merchant_profiles WHERE external_merchant_id=$1`, mid).Scan(&maxAmountMinor)
	require.NoError(t, err)
	require.Equal(t, int64(370_000_000), maxAmountMinor)

	// Initial declaration completion can occur before the revision-zero report
	// has been delivered. Retire the stale report without reusing owner version 1.
	incomplete := input
	incomplete.MerchantID = model.ExternalMerchantID(uuid.New())
	incomplete.RequestID = model.MerchantParticipationRequestID(uuid.New())
	incomplete.ApplicationID = model.MerchantApplicationID(uuid.New())
	incomplete.DeclarationRevision = 0
	incomplete.Event.EventID = uuid.NewString()
	incomplete.Event.PayloadFingerprint = "sha256:" + strings.Repeat("d", 64)
	client.reference = merchant.Reference{
		MerchantID:            incomplete.MerchantID,
		ApplicationID:         incomplete.ApplicationID,
		RequestID:             incomplete.RequestID,
		BusinessLine:          "bnpl",
		Status:                "REQUESTED",
		BaseApplicationStatus: "APPROVED",
		TradeName:             "Second synthetic store",
		AggregateVersion:      1,
	}
	require.NoError(t, uc.Process(ctx, incomplete))

	completed := incomplete
	completed.DeclarationRevision = 1
	completed.Event.EventID = uuid.NewString()
	completed.Event.PayloadFingerprint = "sha256:" + strings.Repeat("e", 64)
	client.reference.DeclarationRevision = 1
	client.reference.AggregateVersion = 2
	client.reference.SelfDeclaration = &declaration
	require.NoError(t, uc.Process(ctx, completed))

	var staleStatus string
	err = pool.Pool.QueryRow(ctx, `
SELECT delivery_status
FROM merchant_participation_progress_deliveries
WHERE request_id = $1 AND owner_version = 1
`, incomplete.RequestID).Scan(&staleStatus)
	require.NoError(t, err)
	require.Equal(t, "superseded", staleStatus)

	before := len(client.reports)
	require.NoError(t, uc.DeliverDue(ctx))
	require.Len(t, client.reports, before+2)
	require.Equal(t, model.MerchantParticipationProvisioning, client.reports[before].Status)
	require.Equal(t, int64(2), client.reports[before].OwnerVersion)
	require.Equal(t, model.MerchantParticipationReady, client.reports[before+1].Status)
	require.Equal(t, int64(3), client.reports[before+1].OwnerVersion)
}

func TestDeclarationRevisionConflictAndBlockedRecovery(t *testing.T) {
	ctx, pool := openParticipationSchema(t)
	mid := model.ExternalMerchantID(uuid.New())
	rid := model.MerchantParticipationRequestID(uuid.New())
	aid := model.MerchantApplicationID(uuid.New())
	client := &merchantClient{
		reference: merchant.Reference{
			MerchantID:            mid,
			ApplicationID:         aid,
			Status:                "REQUESTED",
			DeclarationRevision:   0,
			RequestID:             rid,
			BusinessLine:          "bnpl",
			TradeName:             "Conflict store",
			BaseApplicationStatus: "APPROVED",
		},
		conflictReport: true,
	}
	clk := adapterclock.NewFixed(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC), time.UTC)
	uc, err := merchantprovisioninguc.New(
		pool,
		inboxrp.New(),
		merchantparticipationrp.New(),
		merchantprofilerp.New(),
		client,
		&clk,
		uuidgen.New(),
		lognoop.New(),
		metricsnoop.New(),
	)
	require.NoError(t, err)
	require.NoError(t, uc.WithManagedPolicies(managedpolicyfixture.NewRuntime(
		t,
		&clk,
		managedpolicyfixture.WithMerchantProvisioning(),
	)))

	input := merchantprovisioninguc.Input{
		MerchantID:          mid,
		RequestID:           rid,
		ApplicationID:       aid,
		DeclarationRevision: 0,
		Event: model.InboxEvent{
			EventID:            uuid.NewString(),
			EventType:          "merchant_business_line_participation_requested",
			EventVersion:       "1",
			SourceService:      "merchant_service",
			Payload:            []byte(`{}`),
			PayloadFingerprint: "sha256:" + strings.Repeat("f", 64),
			ConsumerName:       "merchant_participation",
		},
	}
	require.NoError(t, uc.Process(ctx, input))

	// Remote owner_version >= claimed must not mark the rejected report delivered.
	client.reference.DeclarationRevision = 1
	client.reference.OwnerVersion = 1
	client.reference.SelfDeclaration = &model.MerchantSelfDeclaration{
		MaxAmountMinor:  100,
		Currency:        model.IRRCurrency,
		MaxTenureMonths: 3,
	}
	require.NoError(t, uc.DeliverDue(ctx))
	var status string
	err = pool.Pool.QueryRow(ctx, `
SELECT delivery_status
FROM merchant_participation_progress_deliveries
WHERE request_id = $1 AND owner_version = 1
`, rid).Scan(&status)
	require.NoError(t, err)
	require.Equal(t, "blocked", status)

	// Controlled recovery returns the same immutable row to pending.
	require.NoError(t, uc.RequeueBlockedDelivery(ctx, rid, 1))
	var eventID string
	var attemptCount int64
	err = pool.Pool.QueryRow(ctx, `
SELECT delivery_status, progress_event_id::text, attempt_count
FROM merchant_participation_progress_deliveries
WHERE request_id = $1 AND owner_version = 1
`, rid).Scan(&status, &eventID, &attemptCount)
	require.NoError(t, err)
	require.Equal(t, "pending", status)
	require.Zero(t, attemptCount)
	require.Equal(t, client.reports[0].EventID, eventID)
}

func TestFinishRejectsStaleClaim(t *testing.T) {
	ctx, pool := openParticipationSchema(t)
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	requestID := model.MerchantParticipationRequestID(uuid.New())
	merchantID := model.ExternalMerchantID(uuid.New())
	applicationID := model.MerchantApplicationID(uuid.New())
	eventID := uuid.NewString()

	err := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			participationQ := merchantparticipationrp.New().Tx(tx)
			return participationQ.Insert(ctx, model.MerchantParticipation{
				RequestID:           requestID,
				ApplicationID:       applicationID,
				MerchantID:          merchantID,
				EventID:             eventID,
				OwnerVersion:        1,
				DeclarationRevision: 0,
				PolicyID:            "merchant_provisioning",
				PolicyVersion:       "v1",
				ProgressStatus:      model.MerchantParticipationChangesRequested,
				Issues: []model.MerchantParticipationIssue{
					{Field: "currency", Code: "required", Message: "required"},
				},
			}, "", now)
		})
	})
	require.NoError(t, err)

	var first, second, third model.MerchantParticipation
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			participationQ := merchantparticipationrp.New().Tx(tx)
			var err error
			first, err = participationQ.ClaimDue(ctx, now, now.Add(time.Minute))
			return err
		})
	})
	require.NoError(t, err)
	require.Equal(t, int64(1), first.AttemptCount)
	require.Equal(t, int64(1), first.LockVersion)

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			participationQ := merchantparticipationrp.New().Tx(tx)
			var err error
			second, err = participationQ.ClaimDue(ctx, now.Add(2*time.Minute), now.Add(3*time.Minute))
			return err
		})
	})
	require.NoError(t, err)
	require.Equal(t, int64(2), second.AttemptCount)
	require.Equal(t, int64(2), second.LockVersion)

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			participationQ := merchantparticipationrp.New().Tx(tx)
			return participationQ.Finish(ctx, repo.MerchantProgressDeliveryResult{
				RequestID:     first.RequestID,
				OwnerVersion:  first.OwnerVersion,
				LockVersion:   first.LockVersion,
				Status:        "delivered",
				NextAttemptAt: now,
				Now:           now,
			})
		})
	})
	require.ErrorIs(t, err, repo.ErrStaleProgressClaim)

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			participationQ := merchantparticipationrp.New().Tx(tx)
			return participationQ.Finish(ctx, repo.MerchantProgressDeliveryResult{
				RequestID:     second.RequestID,
				OwnerVersion:  second.OwnerVersion,
				LockVersion:   second.LockVersion,
				Status:        "blocked",
				NextAttemptAt: now,
				Now:           now,
			})
		})
	})
	require.NoError(t, err)

	// Requeue grants a fresh retry budget without reusing the original claim token.
	requeueAt := now.Add(4 * time.Minute)
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			participationQ := merchantparticipationrp.New().Tx(tx)
			return participationQ.RequeueBlocked(
				ctx,
				requestID,
				second.OwnerVersion,
				requeueAt,
				"operator_requeue",
			)
		})
	})
	require.NoError(t, err)

	// Requeue must invalidate the last claim before a new worker claims the row.
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			participationQ := merchantparticipationrp.New().Tx(tx)
			return participationQ.Finish(ctx, repo.MerchantProgressDeliveryResult{
				RequestID:     second.RequestID,
				OwnerVersion:  second.OwnerVersion,
				LockVersion:   second.LockVersion,
				Status:        "delivered",
				NextAttemptAt: requeueAt,
				Now:           requeueAt,
			})
		})
	})
	require.ErrorIs(t, err, repo.ErrStaleProgressClaim)

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			participationQ := merchantparticipationrp.New().Tx(tx)
			var err error
			third, err = participationQ.ClaimDue(ctx, requeueAt, requeueAt.Add(time.Minute))
			return err
		})
	})
	require.NoError(t, err)
	require.Equal(t, first.AttemptCount, third.AttemptCount)
	require.Equal(t, second.LockVersion+2, third.LockVersion)
	require.Equal(t, first.EventID, third.EventID)
	require.Equal(t, first.OwnerVersion, third.OwnerVersion)
	require.Equal(t, first.DeclarationRevision, third.DeclarationRevision)
	require.Equal(t, first.ProgressStatus, third.ProgressStatus)
	require.Equal(t, first.Issues, third.Issues)

	// The first claim has the same attempt count again (ABA), but neither old
	// worker may overwrite the currently claimed delivery.
	for _, stale := range []model.MerchantParticipation{first, second} {
		err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				participationQ := merchantparticipationrp.New().Tx(tx)
				return participationQ.Finish(ctx, repo.MerchantProgressDeliveryResult{
					RequestID:     stale.RequestID,
					OwnerVersion:  stale.OwnerVersion,
					LockVersion:   stale.LockVersion,
					Status:        "delivered",
					NextAttemptAt: requeueAt,
					Now:           requeueAt,
				})
			})
		})
		require.ErrorIs(t, err, repo.ErrStaleProgressClaim)
	}

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			participationQ := merchantparticipationrp.New().Tx(tx)
			return participationQ.Finish(ctx, repo.MerchantProgressDeliveryResult{
				RequestID:     third.RequestID,
				OwnerVersion:  third.OwnerVersion,
				LockVersion:   third.LockVersion,
				Status:        "delivered",
				NextAttemptAt: requeueAt,
				Now:           requeueAt,
			})
		})
	})
	require.NoError(t, err)
}
