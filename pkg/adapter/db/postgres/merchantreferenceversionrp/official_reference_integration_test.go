//go:build development && integration

package merchantreferenceversionrp_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestOfficialReferenceVersionAndSubjectProjectionAsRuntimeRole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	dsn := os.Getenv("COLLECTIONS_RUNTIME_TEST_URL")
	require.NotEmpty(t, dsn, "run against the disposable PostgreSQL integration database")
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = "bnpl,pg_catalog"
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })

	id := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())
	subject := model.ExternalSubjectID(uuid.New())
	anotherSubject := model.ExternalSubjectID(uuid.New())
	now := time.Now().UTC()
	versions := merchantreferenceversionrp.New()
	profiles := merchantprofilerp.New()
	ref := merchant.MerchantRef{
		MerchantID: id, ContractingSubjectID: subject, ObservedAt: now,
		TradeName: "Example", CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: 4,
	}
	rollback := errors.New("roll back synthetic rows")
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := versions.Tx(tx)
			floor, err := q.Observe(ctx, repo.MerchantReferenceVersion{MerchantID: id, Version: 99, EventFingerprint: "legacy"})
			require.NoError(t, err)
			require.Zero(t, floor)
			official, err := q.OfficialMerchantFloor(ctx, id)
			require.NoError(t, err)
			require.Nil(t, official, "legacy events are not official RPC evidence")
			floor, err = q.Observe(ctx, ref.VersionObservation())
			require.NoError(t, err)
			require.EqualValues(t, 4, floor)
			official, err = q.OfficialMerchantFloor(ctx, id)
			require.NoError(t, err)
			require.NotNil(t, official)
			require.EqualValues(t, 4, *official)
			ref.ObservedAt = now.Add(time.Second)
			_, err = q.Observe(ctx, ref.VersionObservation())
			require.NoError(t, err)

			outlet := merchant.OutletRef{MerchantID: id, OutletID: outletID, Status: merchant.OperationalStatusActive,
				ObservedAt: now, AggregateVersion: 12, Versions: merchant.ReferenceVersions{OutletAggregateVersion: 12},
				Presences: []model.OutletPresence{model.OutletPresencePhysical},
			}
			require.NoError(t, outlet.Evidence().RequireCurrent(ctx, q))

			profileQ := profiles.Tx(tx)
			profile, err := profileQ.Create(ctx, id, ref.TradeName, model.PendingReviewMerchantStatus,
				[]model.FundingModel{}, []model.SettlementModel{}, []model.Currency{}, model.HighRiskTier,
				0, "", 0, model.IRJurisdiction, now, now)
			require.NoError(t, err)
			applied, err := profileQ.ApplyReferenceProjection(ctx, id, &subject, ref.TradeName,
				model.ActiveMerchantCommercialStatus, 4, now)
			require.NoError(t, err)
			require.True(t, applied)

			applied, err = profileQ.ApplyReferenceProjection(ctx, id, &anotherSubject, ref.TradeName,
				model.ActiveMerchantCommercialStatus, 4, now)
			require.NoError(t, err)
			require.False(t, applied)
			row, err := profileQ.GetByID(ctx, profile.ID)
			require.NoError(t, err)
			require.Equal(t, &subject, row.ExternalSubjectID)
			require.Equal(t, model.PendingReviewMerchantStatus, row.Status)

			ref.ContractingSubjectID = anotherSubject
			_, err = q.Observe(ctx, ref.VersionObservation())
			require.ErrorIs(t, err, repo.ErrMerchantReferenceConflict)

			ref.CommercialStatus = merchant.OperationalStatusSuspended
			ref.AggregateVersion = 5
			_, err = q.Observe(ctx, ref.VersionObservation())
			require.NoError(t, err)
			official, err = q.OfficialMerchantFloor(ctx, id)
			require.NoError(t, err)
			require.NotNil(t, official)
			require.EqualValues(t, 5, *official)
			row, err = profileQ.GetByID(ctx, profile.ID)
			require.NoError(t, err)
			require.EqualValues(t, 4, row.AggregateVersion)
			require.Equal(t, &subject, row.ExternalSubjectID)
			require.ErrorIs(t, (merchant.AdmissionEvidence{MerchantID: id, OutletID: outletID,
				Versions: merchant.ReferenceVersions{MerchantAggregateVersion: 4, OutletAggregateVersion: 12},
			}).RequireCurrent(ctx, q), repo.ErrStaleMerchantReference)
			outlet.VirtualPresenceAttestation = merchant.VirtualPresenceAttested
			require.ErrorIs(t, outlet.Evidence().RequireCurrent(ctx, q), repo.ErrMerchantReferenceConflict)
			return rollback
		})
	})
	require.ErrorIs(t, err, rollback)
}

func TestOfficialMerchantFloorUsesRepeatableReadSnapshot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	dsn := os.Getenv("COLLECTIONS_RUNTIME_TEST_URL")
	require.NotEmpty(t, dsn, "run against the disposable PostgreSQL integration database")
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = "bnpl,pg_catalog"
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	id := model.ExternalMerchantID(uuid.New())
	anotherID := model.ExternalMerchantID(uuid.New())
	versions := merchantreferenceversionrp.New()
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := versions.Tx(tx)
			floor, err := q.OfficialMerchantFloor(ctx, id)
			require.NoError(t, err)
			require.Nil(t, floor)
			err = pool.Conn(ctx, func(ctx context.Context, writer repo.Conn) error {
				return writer.Tx(ctx, func(ctx context.Context, writeTx repo.Tx) error {
					writerQ := versions.Tx(writeTx)
					_, err := writerQ.Observe(ctx, repo.MerchantReferenceVersion{
						MerchantID: id, Version: 5, ReferenceFingerprint: "committed after reader snapshot",
					})
					return err
				})
			})
			require.NoError(t, err)
			floor, err = q.OfficialMerchantFloor(ctx, id)
			require.NoError(t, err)
			require.Nil(t, floor, "the current snapshot cannot mix in the later commit")

			return nil
		})
	})
	require.NoError(t, err)
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := versions.Tx(tx)
			floor, err := q.OfficialMerchantFloor(ctx, id)
			require.NoError(t, err)
			require.NotNil(t, floor)
			require.EqualValues(t, 5, *floor)
			floor, err = q.OfficialMerchantFloor(ctx, anotherID)
			require.NoError(t, err)
			require.Nil(t, floor, "a different merchant must not inherit the floor")

			return nil
		})
	})
	require.NoError(t, err)
}
