package repo

import (
	"context"

	"github.com/google/uuid"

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
	PlanControl(ctx context.Context, profileID model.MerchantProfileID, pointID model.MerchantAcceptancePointID, planID model.FinancingPlanID) (model.PointPlanControlState, error)
	HasPlanEligibility(ctx context.Context, profileID model.MerchantProfileID, pointID model.MerchantAcceptancePointID, planID model.FinancingPlanID) (bool, error)
	// LifecycleCommand returns the immutable command for the exact point revision.
	LifecycleCommand(ctx context.Context, profileID model.MerchantProfileID, pointID model.MerchantAcceptancePointID, revision int64) (uuid.UUID, error)
}

// PointPlanControlRecord identifies the independent control axes of a stable plan.
type PointPlanControlRecord struct {
	PlanID model.FinancingPlanID
	State  model.PointPlanControlState
}

// MerchantAcceptancePointTxQueryer adds durable initial binding to reads.
type MerchantAcceptancePointTxQueryer interface {
	MerchantAcceptancePointQueryer
	// LatestEligibilities reads the last revision for every exact plan/version.
	LatestEligibilities(context.Context, model.MerchantProfileID, model.MerchantAcceptancePointID, []model.PointActivationPlanSelection) ([]model.PointEligibilityEvent, error)
	// PlanControls reads both control axes for the requested stable plans.
	PlanControls(context.Context, model.MerchantProfileID, model.MerchantAcceptancePointID, []model.FinancingPlanID) ([]PointPlanControlRecord, error)
	GetByChannel(ctx context.Context, profileID model.MerchantProfileID, channel model.ExternalSalesChannelID, destinationRevision string) (model.MerchantAcceptancePoint, error)
	Insert(ctx context.Context, point model.MerchantAcceptancePoint) (model.MerchantAcceptancePoint, error)
	RecordTransition(ctx context.Context, event model.MerchantAcceptancePointTransition) error
	RecordEligibility(ctx context.Context, event model.PointEligibilityEvent) error
	RecordPlanControl(ctx context.Context, event model.PointPlanControlEvent) error
}
