//go:build development && integration

package invariants

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestAcceptancePointLifecycleHistory(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))
	owner := insertAcceptancePointProfile(t, f)
	other := insertAcceptancePointProfile(t, f)
	id := insertAgreementScopePoint(t, f, owner)
	anotherID := insertAgreementScopePoint(t, f, owner)
	store := merchantacceptancepointrp.New()

	read := func(id model.MerchantAcceptancePointID) (point model.MerchantAcceptancePoint) {
		t.Helper()
		err := f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			pointsQ := store.Conn(conn)
			var err error
			point, err = pointsQ.GetByID(ctx, owner.ID, id)
			return err
		})
		require.NoError(t, err)

		return point
	}
	write := func(event model.MerchantAcceptancePointTransition) error {
		return f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				pointsQ := store.Tx(tx)
				return pointsQ.RecordTransition(ctx, event)
			})
		})
	}

	point := read(id)
	require.Equal(t, int64(0), point.LifecycleRevision)
	now := time.Unix(1770000000, 0).UTC()
	suspend, err := point.NewTransition(model.SuspendedAcceptancePointStatus, model.SubjectID(uuid.New()), uuid.New(), now)
	require.NoError(t, err)

	forged := suspend
	forged.MerchantProfileID = other.ID
	requireConstraint(t, write(forged), "23503", "fk_acceptance_point_lifecycle_owner")

	gap := suspend
	gap.Revision = 2
	requireConstraint(t, write(gap), "23503", "fk_acceptance_point_lifecycle_predecessor")
	require.NoError(t, write(suspend))

	suspended := read(id)
	require.Equal(t, model.SuspendedAcceptancePointStatus, suspended.Status)
	require.Equal(t, model.ActiveSalesChannel, suspended.SalesChannel.Status)
	require.Equal(t, point.SalesChannel, suspended.SalesChannel)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, read(anotherID).Status)

	resume, err := suspended.NewTransition(model.PendingReadinessAcceptancePointStatus, suspend.Actor, uuid.New(), now.Add(time.Second))
	require.NoError(t, err)

	wrongPriorState := resume
	wrongPriorState.From = model.PendingReadinessAcceptancePointStatus
	wrongPriorState.To = model.TerminatedAcceptancePointStatus
	requireConstraint(t, write(wrongPriorState), "23503", "fk_acceptance_point_lifecycle_predecessor")

	active := resume
	active.To = "active"
	requireConstraint(t, write(active), "23514", "chk_acceptance_point_lifecycle_transition")
	require.NoError(t, write(resume))

	competing := resume
	competing.CommandID = uuid.New()
	competing.To = model.TerminatedAcceptancePointStatus
	requireConstraint(t, write(competing), "23505", "pk_acceptance_point_lifecycle")
	require.Equal(t, int64(2), read(id).LifecycleRevision)

	_, err = f.runtime.Pool.Exec(f.ctx, "DELETE FROM merchant_acceptance_point_lifecycle WHERE acceptance_point_id = $1", id)
	requireConstraint(t, err, "42501", "")
}
