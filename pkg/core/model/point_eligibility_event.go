package model

import (
	"time"

	"github.com/google/uuid"
)

// PointEligibilityScope identifies a financing grant on one acceptance point.
// The channel for this outlet-free flow is always Payment Link.
type PointEligibilityScope struct {
	MerchantProfileID MerchantProfileID
	AcceptancePointID MerchantAcceptancePointID
	PlanID            FinancingPlanID
	PlanVersionID     FinancingPlanVersionID
}

// PointEligibilityEvent is a durable BNPL authorization (operator or system-policy receipt), not a Merchant observation.
type PointEligibilityEvent struct {
	Scope      PointEligibilityScope
	Status     EligibilityStatus
	Revision   int64
	Actor      SubjectID
	CommandID  uuid.UUID
	OccurredAt time.Time
}
