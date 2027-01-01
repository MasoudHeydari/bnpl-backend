package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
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
	GetOpenChannelSuspension(ctx context.Context, owner model.ExternalMerchantID, channel model.ExternalSalesChannelID) (model.PointChannelSuspension, error)
	GetChannelSuspension(ctx context.Context, owner model.ExternalMerchantID, id model.DecisionID) (model.PointChannelSuspension, error)
	GetLatestChannelSuspension(ctx context.Context, owner model.ExternalMerchantID, channel model.ExternalSalesChannelID) (model.PointChannelSuspension, error)
	ListPointLifecycle(ctx context.Context, profile model.MerchantProfileID, point model.MerchantAcceptancePointID, beforeRevision int64, limit int) ([]PointLifecycleHistoryRow, error)
	GetSuspensionReview(ctx context.Context, suspension model.DecisionID, id uuid.UUID) (model.PointSuspensionReview, error)
	ListSuspensionReviews(ctx context.Context, suspension model.DecisionID, before *time.Time, beforeID uuid.UUID, limit int) ([]model.PointSuspensionReview, error)
	ListChannelSuspensions(ctx context.Context, owner model.ExternalMerchantID, channel model.ExternalSalesChannelID, beforeGeneration int64, limit int) ([]model.PointChannelSuspension, error)
	ListAdminSuspensionReviews(ctx context.Context, filter PointSuspensionReviewFilter, page pagination.KeysetRequest) ([]PointSuspensionReviewRow, error)
	HasOpenSuspensionReview(ctx context.Context, suspension model.DecisionID) (bool, error)
}

// PointSuspensionReviewFilter scopes the operator queue to durable identities.
type PointSuspensionReviewFilter struct {
	MerchantID *model.ExternalMerchantID
	PointID    *model.MerchantAcceptancePointID
	ChannelID  model.ExternalSalesChannelID
	ReviewID   *uuid.UUID
	Status     string
}

// PointSuspensionReviewRow joins each review to its exact channel restriction.
type PointSuspensionReviewRow struct {
	model.PointSuspensionReview
	MerchantID model.ExternalMerchantID        `db:"external_merchant_id"`
	PointID    model.MerchantAcceptancePointID `db:"acceptance_point_id"`
	ChannelID  model.ExternalSalesChannelID    `db:"external_sales_channel_id"`
}

// PointLifecycleHistoryRow reads the specialized governed lifecycle evidence.
type PointLifecycleHistoryRow struct {
	PointID            model.MerchantAcceptancePointID     `db:"acceptance_point_id"`
	Revision           int64                               `db:"revision"`
	PreviousStatus     model.MerchantAcceptancePointStatus `db:"from_status"`
	Status             model.MerchantAcceptancePointStatus `db:"to_status"`
	DecisionID         model.DecisionID                    `db:"decision_id"`
	ActorType          model.DecisionActorType             `db:"actor_type"`
	Actor              model.SubjectID                     `db:"actor_subject_id"`
	Tenant             model.TenantID                      `db:"actor_tenant_id"`
	Context            model.ContextID                     `db:"actor_context_id"`
	ReasonCode         string                              `db:"reason_code"`
	PublicReason       string                              `db:"public_reason"`
	InternalNote       string                              `db:"internal_note"`
	OccurredAt         time.Time                           `db:"occurred_at"`
	ActivationEvidence json.RawMessage                     `db:"activation_evidence"`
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
	RecordChannelSuspension(ctx context.Context, suspension model.PointChannelSuspension) error
	RecordSuspensionReview(ctx context.Context, review model.PointSuspensionReview) error
	ResolveSuspensionReview(ctx context.Context, review model.PointSuspensionReview) error
	ReleaseChannelSuspension(ctx context.Context, suspension, release model.DecisionID, at time.Time) error
}
