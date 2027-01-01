//go:build development && integration

package merchantpaymentlinkrp_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/pointfixture"
)

func TestPreparePointLinkWithExactOwner(t *testing.T) {
	f := setupPGLinkFixture(t)
	points := merchantacceptancepointrp.New()
	newPoint := func() model.MerchantAcceptancePointID {
		id := model.MerchantAcceptancePointID(uuid.New())
		_, err := f.pool.Exec(f.ctx, `INSERT INTO merchant_acceptance_points (
			id, merchant_profile_id, external_merchant_id, external_sales_channel_id,
			sales_channel_kind, sales_channel_status, reference_version, destination_revision, observed_at
		) VALUES ($1,$2,$3,$4,'social_media','active','reference-1','destination-1',$5)`,
			id, f.profile, f.merchant, uuid.NewString(), f.now)
		require.NoError(t, err)

		return id
	}

	scope := model.MerchantPointPaymentLinkScope{
		MerchantProfileID: f.profile, ExternalMerchantID: f.merchant, AcceptancePointID: newPoint(),
	}
	created, err := f.uc.PreparePointLink(f.ctx, points, scope, "prepare-point")
	require.NoError(t, err)
	require.False(t, created.ID.IsZero())
	require.Equal(t, created.ID, created.RootLinkID)
	require.EqualValues(t, 1, created.Version)

	replayed, err := f.uc.PreparePointLink(f.ctx, points, scope, "prepare-point")
	require.NoError(t, err)
	require.Equal(t, created, replayed)

	otherPoint := scope
	otherPoint.AcceptancePointID = newPoint()
	_, err = f.uc.PreparePointLink(f.ctx, points, otherPoint, "prepare-point")
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	otherOwner := scope
	otherOwner.ExternalMerchantID = model.ExternalMerchantID(uuid.New())
	_, err = f.uc.PreparePointLink(f.ctx, points, otherOwner, "prepare-point")
	require.Error(t, err)

	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			linksQ := merchantpaymentlinkrp.New().Tx(tx)
			pointLinksQ := linksQ.(repo.MerchantPointPaymentLinkTxQueryer)
			stored, err := pointLinksQ.LockPointVersion(ctx, scope, created.ID)
			require.NoError(t, err)
			require.Equal(t, created, stored)

			_, err = pointLinksQ.LockPointVersion(ctx, otherPoint, created.ID)
			require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

			_, err = linksQ.GetByID(ctx, created.ID)
			require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

			return nil
		})
	}))

	rotated, err := f.uc.RotatePreparedPointLink(
		f.ctx,
		points,
		scope,
		created.RootLinkID,
		"rotate-point",
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, created.ID, rotated.RootLinkID)
	require.EqualValues(t, 2, rotated.Version)
	require.NotEqual(t, created.ID, rotated.ID)
	rotationReplay, err := f.uc.RotatePreparedPointLink(
		f.ctx,
		points,
		scope,
		created.RootLinkID,
		"rotate-point",
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, rotated, rotationReplay)
	_, err = f.uc.RotatePreparedPointLink(
		f.ctx,
		points,
		scope,
		created.RootLinkID,
		"still-in-grace",
		nil,
	)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	zero := time.Duration(0)
	_, err = f.uc.RotatePreparedPointLink(
		f.ctx,
		points,
		scope,
		created.RootLinkID,
		"rotate-point",
		&zero,
	)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			pointsQ := points.Tx(tx)
			point, err := pointsQ.GetByID(ctx, f.profile, scope.AcceptancePointID)
			if err != nil {
				return err
			}

			event, err := point.NewTransition(model.SuspendedAcceptancePointStatus, model.SubjectID(uuid.New()), uuid.New(), f.now)
			if err != nil {
				return err
			}

			governed, decisionErr := pointfixture.WithDecision(ctx, tx, event)

			if decisionErr != nil {

				return decisionErr

			}

			return pointsQ.RecordTransition(ctx, governed)
		})
	}))
	_, err = f.uc.PreparePointLink(f.ctx, points, scope, "prepare-point")
	require.Error(t, err)
	_, err = f.uc.PreparePointLink(f.ctx, points, scope, "after-suspension")
	require.Error(t, err)

	_, err = f.uc.RevokePreparedPointLink(f.ctx, points, otherPoint, created.RootLinkID)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
	revoked, err := f.uc.RevokePreparedPointLink(f.ctx, points, scope, created.RootLinkID)
	require.NoError(t, err)
	require.Equal(t, []model.MerchantPaymentLinkID{created.ID, rotated.ID}, revoked)
	revokedAgain, err := f.uc.RevokePreparedPointLink(f.ctx, points, scope, created.RootLinkID)
	require.NoError(t, err)
	require.Equal(t, revoked, revokedAgain)
}
