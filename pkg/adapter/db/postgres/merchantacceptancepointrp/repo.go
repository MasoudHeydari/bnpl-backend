package merchantacceptancepointrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.MerchantAcceptancePoint = (*Repo)(nil)

// Repo implements the PostgreSQL acceptance-point store.
type Repo struct{}

func New() *Repo { return &Repo{} }

func (*Repo) Conn(conn repo.Conn) repo.MerchantAcceptancePointQueryer {
	return queryer[*postgres.Conn]{db: postgres.MustConn(conn)}
}

func (*Repo) Tx(tx repo.Tx) repo.MerchantAcceptancePointTxQueryer {
	db := postgres.MustTx(tx)
	return txQueryer{queryer: queryer[*postgres.Tx]{db: db}}
}

type queryer[Q postgres.Queryer] struct{ db Q }

type txQueryer struct{ queryer[*postgres.Tx] }

type pointRow struct {
	ID                          model.MerchantAcceptancePointID     `db:"id"`
	ProfileID                   model.MerchantProfileID             `db:"merchant_profile_id"`
	ExternalMerchantID          model.ExternalMerchantID            `db:"external_merchant_id"`
	ChannelID                   model.ExternalSalesChannelID        `db:"external_sales_channel_id"`
	ChannelKind                 model.SalesChannelKind              `db:"sales_channel_kind"`
	ChannelStatus               model.SalesChannelStatus            `db:"sales_channel_status"`
	ReferenceVersion            string                              `db:"reference_version"`
	DestinationRevision         string                              `db:"destination_revision"`
	ObservedAt                  time.Time                           `db:"observed_at"`
	Status                      model.MerchantAcceptancePointStatus `db:"status"`
	LifecycleRevision           int64                               `db:"lifecycle_revision"`
	EverActivated               bool                                `db:"ever_activated"`
	ChannelSuspensionGeneration int64                               `db:"channel_suspension_generation"`
	ChannelSuspended            bool                                `db:"channel_suspended"`
}

const pointColumns = `id, merchant_profile_id, external_merchant_id, external_sales_channel_id,
sales_channel_kind, sales_channel_status, reference_version, destination_revision, observed_at`

func (r pointRow) model() model.MerchantAcceptancePoint {
	return model.MerchantAcceptancePoint{
		ID:                r.ID,
		MerchantProfileID: r.ProfileID,
		SalesChannel: model.SalesChannelSnapshot{
			ID:                  r.ChannelID,
			ExternalMerchantID:  r.ExternalMerchantID,
			Kind:                r.ChannelKind,
			Status:              r.ChannelStatus,
			ReferenceVersion:    r.ReferenceVersion,
			DestinationRevision: r.DestinationRevision,
			ObservedAt:          r.ObservedAt.UTC(),
		},
		Status:                      r.Status,
		LifecycleRevision:           r.LifecycleRevision,
		EverActivated:               r.EverActivated,
		ChannelSuspended:            r.ChannelSuspended,
		ChannelSuspensionGeneration: r.ChannelSuspensionGeneration,
	}
}

func (q queryer[Q]) GetByID(
	ctx context.Context,
	profileID model.MerchantProfileID,
	pointID model.MerchantAcceptancePointID,
) (model.MerchantAcceptancePoint, error) {
	const op = "merchantacceptancepointrp.GetByID"
	const query = pointSelect + ` WHERE p.merchant_profile_id = $1 AND p.id = $2`

	row, err := postgres.QueryOne[pointRow](ctx, q.db, op, query, profileID, pointID)
	if err != nil {
		return model.MerchantAcceptancePoint{}, err
	}

	return row.model(), nil
}

const pointSelect = `SELECT ` + pointColumns + `,
		COALESCE(last_event.to_status, p.status) AS status, COALESCE(last_event.revision, 0) AS lifecycle_revision,
		EXISTS(SELECT 1 FROM merchant_acceptance_point_lifecycle h WHERE h.acceptance_point_id=p.id AND h.to_status='active') AS ever_activated,
		bnpl.merchant_point_channel_held(p.external_merchant_id,p.external_sales_channel_id) AS channel_suspended,
        bnpl.merchant_point_channel_generation(p.external_merchant_id,p.external_sales_channel_id) AS channel_suspension_generation
		FROM merchant_acceptance_points p
		LEFT JOIN LATERAL (
			SELECT e.to_status, e.revision FROM merchant_acceptance_point_lifecycle e
			WHERE e.acceptance_point_id = p.id ORDER BY e.revision DESC LIMIT 1
		) last_event ON true`

func (q txQueryer) GetByChannel(ctx context.Context, profileID model.MerchantProfileID, channel model.ExternalSalesChannelID, destinationRevision string) (model.MerchantAcceptancePoint, error) {
	const op = "merchantacceptancepointrp.GetByChannel"
	const query = pointSelect + ` WHERE p.merchant_profile_id=$1 AND p.external_sales_channel_id=$2 AND p.destination_revision=$3`
	row, err := postgres.QueryOne[pointRow](ctx, q.db, op, query, profileID, channel, destinationRevision)
	if err != nil {
		return model.MerchantAcceptancePoint{}, err
	}

	return row.model(), nil
}

func (q txQueryer) Insert(ctx context.Context, point model.MerchantAcceptancePoint) (model.MerchantAcceptancePoint, error) {
	const op = "merchantacceptancepointrp.Insert"
	const query = `INSERT INTO merchant_acceptance_points (` + pointColumns + `, status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING ` + pointColumns + `, status, 0::bigint AS lifecycle_revision, false AS ever_activated, false AS channel_suspended, bnpl.merchant_point_channel_generation(external_merchant_id,external_sales_channel_id) AS channel_suspension_generation`

	snapshot := point.SalesChannel
	row, err := postgres.QueryOne[pointRow](
		ctx,
		q.db,
		op,
		query,
		point.ID,
		point.MerchantProfileID,
		snapshot.ExternalMerchantID,
		snapshot.ID,
		snapshot.Kind,
		snapshot.Status,
		snapshot.ReferenceVersion,
		snapshot.DestinationRevision,
		snapshot.ObservedAt,
		point.Status,
	)
	if err != nil {
		return model.MerchantAcceptancePoint{}, err
	}

	return row.model(), nil
}
