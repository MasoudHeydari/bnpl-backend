package model

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var ErrAdministrativePointSuspension = errors.New("administrative acceptance point channel suspension requires an approved review")

// PointChannelSuspension is the administrative restriction for the exact
// Merchant-owned sales-channel identity, independent of destination revisions.
type PointChannelSuspension struct {
	DecisionID      DecisionID                `db:"decision_id"`
	PointID         MerchantAcceptancePointID `db:"acceptance_point_id"`
	ProfileID       MerchantProfileID         `db:"merchant_profile_id"`
	MerchantID      ExternalMerchantID        `db:"external_merchant_id"`
	ChannelID       ExternalSalesChannelID    `db:"external_sales_channel_id"`
	Generation      int64                     `db:"generation"`
	PointRevision   int64                     `db:"point_revision"`
	Actor           SubjectID                 `db:"actor_subject_id"`
	Tenant          TenantID                  `db:"actor_tenant_id"`
	Context         ContextID                 `db:"actor_context_id"`
	PublicReason    string                    `db:"public_reason"`
	InternalNote    string                    `db:"internal_note"`
	CreatedAt       time.Time                 `db:"created_at"`
	ReleaseDecision *DecisionID               `db:"released_decision_id"`
	ReleasedAt      *time.Time                `db:"released_at"`
}

type PointSuspensionResolution string

const (
	ApprovedPointSuspensionReview PointSuspensionResolution = "approved"
	RejectedPointSuspensionReview PointSuspensionResolution = "rejected"
)

func (r PointSuspensionResolution) IsValid() bool {
	return r == ApprovedPointSuspensionReview || r == RejectedPointSuspensionReview
}

// PointSuspensionReview is one immutable request with at most one terminal
// decision on the exact administrative suspension generation.
type PointSuspensionReview struct {
	ID                 uuid.UUID                  `db:"id"`
	SuspensionDecision DecisionID                 `db:"suspension_decision_id"`
	Requester          SubjectID                  `db:"requester_subject_id"`
	RequesterTenant    TenantID                   `db:"requester_tenant_id"`
	RequesterContext   ContextID                  `db:"requester_context_id"`
	Explanation        string                     `db:"explanation"`
	RequestedAt        time.Time                  `db:"requested_at"`
	ResolutionDecision *DecisionID                `db:"resolution_decision_id"`
	Resolution         *PointSuspensionResolution `db:"resolution"`
	Reviewer           *SubjectID                 `db:"reviewer_subject_id"`
	ReviewerTenant     *TenantID                  `db:"reviewer_tenant_id"`
	ReviewerContext    *ContextID                 `db:"reviewer_context_id"`
	PublicReason       *string                    `db:"public_reason"`
	InternalNote       *string                    `db:"internal_note"`
	ResolvedAt         *time.Time                 `db:"resolved_at"`
}
