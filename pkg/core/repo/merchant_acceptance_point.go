package repo

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantAcceptancePoint stores and loads BNPL acceptance point bindings.
type MerchantAcceptancePoint interface {
	Conn(conn Conn) MerchantAcceptancePointQueryer
	Tx(tx Tx) MerchantAcceptancePointTxQueryer
}

// MerchantAcceptancePointQueryer reads points within a single merchant profile.
type MerchantAcceptancePointQueryer interface {
	GetByID(
		ctx context.Context,
		profileID model.MerchantProfileID,
		pointID model.MerchantAcceptancePointID,
	) (model.MerchantAcceptancePoint, error)
	LatestEligibility(ctx context.Context, scope model.PointEligibilityScope) (model.PointEligibilityEvent, error)
}

// MerchantAcceptancePointTxQueryer adds durable initial binding to reads.
type MerchantAcceptancePointTxQueryer interface {
	MerchantAcceptancePointQueryer
	Insert(ctx context.Context, point model.MerchantAcceptancePoint) (model.MerchantAcceptancePoint, error)
	RecordTransition(ctx context.Context, event model.MerchantAcceptancePointTransition) error
	RecordEligibility(ctx context.Context, event model.PointEligibilityEvent) error
}
