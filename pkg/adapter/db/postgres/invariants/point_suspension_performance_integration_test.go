//go:build development && integration

package invariants

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// explainPointSuspensionReads measures the production repository queries on
// actual governed review history, not fabricated or disabled invariants.
func explainPointSuspensionReads(t *testing.T, f *securityFixture, hold model.PointChannelSuspension, withTx func(repo.TxHandler) error) {
	t.Helper()
	const count = 500
	points := merchantacceptancepointrp.New()
	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		q := points.Tx(tx)
		d := decisionrp.New().Tx(tx)
		for i := range count {
			at := hold.CreatedAt.Add(time.Duration(i+1) * time.Microsecond)
			review := model.PointSuspensionReview{ID: uuid.New(), SuspensionDecision: hold.DecisionID, Requester: hold.Actor, RequesterTenant: hold.Tenant, RequesterContext: hold.Context, Explanation: "synthetic performance review", RequestedAt: at}
			if err := q.RecordSuspensionReview(ctx, review); err != nil {
				return err
			}
			actor := hold.Actor.UUID()
			decision, err := d.Create(ctx, model.EligibilityDecisionType, model.MerchantAcceptancePointDecisionTargetType, hold.PointID.UUID(), model.DeniedDecisionOutcome, []string{"POINT_RESUMPTION_REJECTED"}, "merchant-acceptance-point-lifecycle", "1", model.IRJurisdiction, model.AdminDecisionActorType, &actor, &hold.DecisionID, nil, nil, at, at, "", "")
			if err != nil {
				return err
			}
			resolution := model.RejectedPointSuspensionReview
			public, internal := "synthetic review reason", ""
			review.ResolutionDecision = &decision.ID
			review.Resolution = &resolution
			review.Reviewer = &hold.Actor
			review.ReviewerTenant = &hold.Tenant
			review.ReviewerContext = &hold.Context
			review.PublicReason, review.InternalNote = &public, &internal
			review.ResolvedAt = &at
			if err = q.ResolveSuspensionReview(ctx, review); err != nil {
				return err
			}
		}
		return nil
	}))
	_, err := f.admin.Exec(f.ctx, "ANALYZE bnpl.merchant_point_suspension_reviews; ANALYZE bnpl.merchant_point_channel_suspensions")
	require.NoError(t, err)
	tr := &collectionPerfTrace{}
	cfg := f.runtime.Config()
	cfg.ConnConfig.Tracer = tr
	pool, err := postgres.NewPool(f.ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	tr.take()
	reads := []struct {
		name string
		call func(context.Context, repo.MerchantAcceptancePointQueryer) error
	}{
		{"open hold", func(ctx context.Context, q repo.MerchantAcceptancePointQueryer) error {
			_, err := q.GetOpenChannelSuspension(ctx, hold.MerchantID, hold.ChannelID)
			return err
		}},
		{"open review", func(ctx context.Context, q repo.MerchantAcceptancePointQueryer) error {
			open, err := q.HasOpenSuspensionReview(ctx, hold.DecisionID)
			require.False(t, open)
			return err
		}},
		{"history page", func(ctx context.Context, q repo.MerchantAcceptancePointQueryer) error {
			rows, err := q.ListSuspensionReviews(ctx, hold.DecisionID, nil, uuid.Nil, 21)
			require.Len(t, rows, 21)
			return err
		}},
		{"global operator queue", func(ctx context.Context, q repo.MerchantAcceptancePointQueryer) error {
			rows, err := q.ListAdminSuspensionReviews(ctx, repo.PointSuspensionReviewFilter{Status: "rejected"}, pagination.KeysetRequest{Limit: 20, Order: pagination.OrderDesc})
			require.Len(t, rows, 21)
			return err
		}},
	}
	for _, r := range reads {
		require.NoError(t, pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error { return r.call(ctx, points.Conn(conn)) }))
		statements := tr.take()
		require.Len(t, statements, 1, r.name)
		var plan json.RawMessage
		require.NoError(t, f.runtime.QueryRow(f.ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+statements[0].SQL, statements[0].Args...).Scan(&plan))
		t.Logf("POINT_SUSPENSION_EXPLAIN reviews=%d name=%s queries=%d %s", count, r.name, len(statements), plan)
	}
}
