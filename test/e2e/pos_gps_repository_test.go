//go:build e2e

package e2e_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantoutletrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestE2E_POSGPSRepositoryRowShape(t *testing.T) {
	resetDatabase(t)
	ctx := context.Background()
	pool := &postgres.Pool{Pool: testDB}
	outlets := merchantoutletrp.New()
	makeOutlet := func(presences string) model.MerchantOutletID {
		_, id := insertMerchantOutletStack(
			t,
			model.ExternalMerchantID(uuid.New()),
			model.ExternalOutletID(uuid.New()),
			confirmSagaReturnDest,
			presences,
		)
		return id
	}
	add := func(outlet model.MerchantOutletID, id model.ExternalPosGpsID, enabled bool, at time.Time) {
		_, err := testDB.Exec(ctx, `
INSERT INTO bnpl.merchant_pos_terminals (merchant_outlet_id, external_pos_gps_id, enabled, created_at)
VALUES ($1, $2, $3, $4)`,
			outlet,
			id,
			enabled,
			at,
		)
		require.NoError(t, err)
	}
	first := model.ExternalPosGpsID(uuid.MustParse("00000000-0000-4000-8000-000000000001"))
	second := model.ExternalPosGpsID(uuid.MustParse("00000000-0000-4000-8000-000000000002"))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	physical := makeOutlet(`["PHYSICAL"]`)
	add(physical, second, true, now)
	add(physical, first, true, now)
	add(physical, model.ExternalPosGpsID(uuid.New()), true, now.Add(time.Second))
	add(physical, model.ExternalPosGpsID(uuid.New()), false, now.Add(-time.Second))
	single := makeOutlet(`["PHYSICAL"]`)
	singleID := model.ExternalPosGpsID(uuid.New())
	add(single, singleID, true, now)
	disabled := makeOutlet(`["PHYSICAL"]`)
	add(disabled, model.ExternalPosGpsID(uuid.New()), false, now)
	empty := makeOutlet(`["PHYSICAL"]`)
	virtual := makeOutlet(`["VIRTUAL"]`)
	add(virtual, model.ExternalPosGpsID(uuid.New()), true, now)

	for _, tc := range []struct {
		name   string
		outlet model.MerchantOutletID
		want   model.ExternalPosGpsID
	}{
		{"enabled_deterministic_order", physical, first},
		{"one_enabled_terminal", single, singleID},
		{"disabled", disabled, model.ExternalPosGpsID{}},
		{"no_terminal", empty, model.ExternalPosGpsID{}},
		{"non_physical", virtual, model.ExternalPosGpsID{}},
		{"missing_outlet", model.MerchantOutletID(uuid.New()), model.ExternalPosGpsID{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var actual model.ExternalPosGpsID
			var err error
			require.NotPanics(t, func() {
				err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
					outletQ := outlets.Conn(conn)
					var loadErr error
					actual, loadErr = outletQ.GetEnabledPosGpsIDByOutletID(ctx, tc.outlet)
					return loadErr
				})
			})
			if tc.want.IsZero() {
				require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.want, actual)
		})
	}

	t.Run("transaction_queryer", func(t *testing.T) {
		err := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				outletQ := outlets.Tx(tx)
				actual, err := outletQ.GetEnabledPosGpsIDByOutletID(ctx, physical)
				require.NoError(t, err)
				require.Equal(t, first, actual)
				return nil
			})
		})
		require.NoError(t, err)
	})
}
