package model

import (
	"math"
	"time"

	"github.com/google/uuid"
)

// PointPlanControlAxis separates voluntary pause from administrative suspension.
// Neither axis grants eligibility, legal consent, or a new financial operation.
type PointPlanControlAxis string

const (
	PointPlanMerchantControl PointPlanControlAxis = "merchant"
	PointPlanAdminControl    PointPlanControlAxis = "administrator"
)

// PointPlanControlState is independent of the Point security revision and plan
// version, so a new version cannot silently lift an administrative suspension.
type PointPlanControlState struct {
	Revision       int64
	MerchantPaused bool
	AdminSuspended bool
}

func (s PointPlanControlState) Blocked() bool { return s.MerchantPaused || s.AdminSuspended }

func (s PointPlanControlState) WithControl(axis PointPlanControlAxis, blocked bool, expected int64) (PointPlanControlState, error) {
	if expected < 0 || s.Revision != expected || s.Revision == math.MaxInt64 {
		return PointPlanControlState{}, ErrInvalidAcceptancePointTransition
	}

	next := s
	switch axis {
	case PointPlanMerchantControl:
		next.MerchantPaused = blocked

	case PointPlanAdminControl:
		next.AdminSuspended = blocked

	default:
		return PointPlanControlState{}, ErrInvalidAcceptancePointTransition
	}

	if next != s {
		next.Revision++
	}

	return next, nil
}

// PointPlanControlEvent is append-only and never changes a point or contract.
type PointPlanControlEvent struct {
	MerchantProfileID MerchantProfileID
	PointID           MerchantAcceptancePointID
	PlanID            FinancingPlanID
	Revision          int64
	Axis              PointPlanControlAxis
	Blocked           bool
	Actor             SubjectID
	Tenant            TenantID
	Context           ContextID
	Reason            string
	CommandID         uuid.UUID
	OccurredAt        time.Time
}
