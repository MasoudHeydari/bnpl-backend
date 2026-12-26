//go:build development && integration

package invariants

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/stretchr/testify/require"
)

func TestAcceptancePointStorageAndRuntimePrivileges(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

	profileA := insertAcceptancePointProfile(t, f)
	profileB := insertAcceptancePointProfile(t, f)
	store := merchantacceptancepointrp.New()
	channel := model.ExternalSalesChannelID("provider-social-15")
	snapshot := model.SalesChannelSnapshot{
		ID:                  channel,
		ExternalMerchantID:  profileA.ExternalMerchantID,
		Kind:                model.SocialMediaSalesChannel,
		Status:              model.ActiveSalesChannel,
		ReferenceVersion:    "version-1",
		DestinationRevision: "material-1",
		ObservedAt:          time.Unix(1770000000, 0).UTC(),
	}
	point, err := model.NewMerchantAcceptancePoint(
		model.MerchantAcceptancePointID(uuid.New()),
		profileA,
		channel,
		snapshot,
	)
	require.NoError(t, err)

	insert := func(point model.MerchantAcceptancePoint) error {
		return f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				pointsQ := store.Tx(tx)
				inserted, err := pointsQ.Insert(ctx, point)
				if err != nil {
					return err
				}

				require.Equal(t, point, inserted)
				return nil
			})
		})
	}
	require.NoError(t, insert(point))

	err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		pointsQ := store.Conn(conn)
		stored, err := pointsQ.GetByID(ctx, profileA.ID, point.ID)
		require.NoError(t, err)
		require.Equal(t, point, stored)

		_, err = pointsQ.GetByID(ctx, profileB.ID, point.ID)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
		return nil
	})
	require.NoError(t, err)

	duplicate := point
	duplicate.ID = model.MerchantAcceptancePointID(uuid.New())
	duplicate.SalesChannel.ReferenceVersion = "display-edit-version-2"
	requireConstraint(t, insert(duplicate), "23505", "uq_acceptance_points_channel_destination")

	forged := duplicate
	forged.MerchantProfileID = profileB.ID
	requireConstraint(t, insert(forged), "23503", "fk_acceptance_points_merchant_owner")

	replacement := duplicate
	replacement.SalesChannel.DestinationRevision = "material-2"
	require.NoError(t, insert(replacement))

	for _, statement := range []string{
		"UPDATE merchant_acceptance_points SET status = 'active' WHERE id = $1",
		"UPDATE merchant_acceptance_points SET external_sales_channel_id = 'other' WHERE id = $1",
		"DELETE FROM merchant_acceptance_points WHERE id = $1",
	} {
		_, err := f.runtime.Pool.Exec(f.ctx, statement, point.ID)
		requireConstraint(t, err, "42501", "")
	}
}

func insertAcceptancePointProfile(t *testing.T, f *securityFixture) model.MerchantProfile {
	t.Helper()

	profile := model.MerchantProfile{
		ID:                 model.MerchantProfileID(uuid.New()),
		ExternalMerchantID: model.ExternalMerchantID(uuid.New()),
	}
	_, err := f.admin.Exec(
		f.ctx,
		`INSERT INTO bnpl.merchant_profiles (
		   id, external_merchant_id, display_name, status, risk_tier, max_tenure_months, jurisdiction
		 ) VALUES ($1,$2,'test','pending_review','high',0,'IR')`,
		profile.ID,
		profile.ExternalMerchantID,
	)
	require.NoError(t, err)

	return profile
}
