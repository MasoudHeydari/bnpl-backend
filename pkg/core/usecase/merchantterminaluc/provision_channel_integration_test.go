//go:build development && integration

package merchantterminaluc

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantoutletrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpurchasechanneleligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantterminalrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPostgreSQLTerminalIssuanceFencesConcurrentChannelRevocation(t *testing.T) {
	dsn := os.Getenv("COLLECTIONS_RUNTIME_TEST_URL")
	require.NotEmpty(t, dsn, "requires a disposable PostgreSQL runtime fixture")
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	ip := net.ParseIP(cfg.ConnConfig.Host)
	require.True(t, cfg.ConnConfig.Host == "localhost" || ip != nil && ip.IsLoopback())
	require.Equal(t, "bnpl", cfg.ConnConfig.User)

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	profiles, outlets, channels := merchantprofilerp.New(), merchantoutletrp.New(), merchantpurchasechanneleligibilityrp.New()
	merchantID, outletID := model.ExternalMerchantID(uuid.New()), model.ExternalOutletID(uuid.New())
	h := newHarness(t)
	profile, outlet, eligibility := createTerminalFenceFixture(
		t,
		pool,
		profiles,
		outlets,
		channels,
		merchantID,
		outletID,
		h.now,
	)
	ref := &recordingReference{}
	uc, err := New(
		pool,
		profiles,
		outlets,
		channels,
		merchantterminalrp.New(),
		ref,
		merchantreferenceversionrp.New(),
		h.uc.hasher,
		h.uc.box,
		adapterclock.NewFixed(h.now, time.UTC),
		h.uc.cfg,
	)
	require.NoError(t, err)

	writer, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() {
		err := writer.Rollback(ctx)
		if !errors.Is(err, pgx.ErrTxClosed) {
			require.NoError(t, err)
		}
	}()

	var writerPID int
	err = writer.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&writerPID)
	require.NoError(t, err)
	writerQ := &postgres.Tx{Tx: writer}
	_, err = merchantprofilerp.LockByID(ctx, writerQ, profile.ID)
	require.NoError(t, err)
	_, err = merchantpurchasechanneleligibilityrp.UpdateStatus(
		ctx,
		writerQ,
		eligibility.ID,
		model.RevokedEligibilityStatus,
		nil,
		&h.now,
		h.now,
	)
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() {
		_, provisionErr := uc.Provision(ctx, ProvisionInput{
			ExternalMerchantID: merchantID,
			ExternalOutletID:   outletID,
			Channel:            model.OnlinePurchaseChannel,
			IdempotencyKey:     "concurrent-channel-revocation",
		})
		done <- provisionErr
	}()

	require.Eventually(t, func() bool {
		var waiting bool
		err := pool.QueryRow(ctx, `
SELECT EXISTS (
	SELECT 1 FROM pg_stat_activity
	WHERE $1 = ANY(pg_blocking_pids(pid)) AND query LIKE '%merchant_profiles%FOR UPDATE%'
)`, writerPID).Scan(&waiting)
		return err == nil && waiting
	}, 3*time.Second, 20*time.Millisecond, "provisioning must wait for the real merchant-profile lock")
	require.EqualValues(t, 0, ref.calls.Load())

	err = writer.Commit(ctx)
	require.NoError(t, err)

	select {
	case err = <-done:
		requireCode(t, err, cerr.CodeForbidden)

	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	require.Zero(t, ref.calls.Load())
	var count int
	err = pool.QueryRow(ctx, "SELECT count(*) FROM merchant_terminals WHERE merchant_outlet_id = $1", outlet.ID).Scan(&count)
	require.NoError(t, err)
	require.Zero(t, count)
}

func createTerminalFenceFixture(
	t *testing.T,
	pool repo.Pool,
	profiles *merchantprofilerp.Repo,
	outlets repo.MerchantOutlet,
	channels repo.MerchantPurchaseChannelEligibility,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	now time.Time,
) (model.MerchantProfile, model.MerchantOutlet, model.MerchantPurchaseChannelEligibility) {
	t.Helper()

	var (
		profile     model.MerchantProfile
		outlet      model.MerchantOutlet
		eligibility model.MerchantPurchaseChannelEligibility
	)

	err := pool.Conn(t.Context(), func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			profilesQ := profiles.Tx(tx)
			outletsQ := outlets.Tx(tx)
			channelsQ := channels.Tx(tx)
			var err error

			profile, err = profilesQ.Create(
				ctx,
				merchantID,
				"Isolated terminal fence fixture",
				model.PendingReviewMerchantStatus,
				[]model.FundingModel{},
				[]model.SettlementModel{},
				[]model.Currency{},
				model.HighRiskTier,
				0,
				"",
				0,
				model.IRJurisdiction,
				now,
				now,
			)
			if err != nil {
				return err
			}

			profile, err = profiles.ChangeParticipationStatus(
				ctx,
				tx,
				profile.ID,
				model.ActiveMerchantStatus,
				now,
			)
			if err != nil {
				return err
			}

			outlet, err = outletsQ.Create(
				ctx,
				profile.ID,
				merchantID,
				outletID,
				model.ActiveOutletStatus,
				[]model.OutletPresence{model.OutletPresenceVirtual},
				model.IRJurisdiction,
				now,
				now,
			)
			if err != nil {
				return err
			}

			eligibility, err = channelsQ.Create(
				ctx,
				profile.ID,
				model.OnlinePurchaseChannel,
				model.ApprovedEligibilityStatus,
				now,
			)

			return err
		})
	})
	require.NoError(t, err)

	return profile, outlet, eligibility
}
