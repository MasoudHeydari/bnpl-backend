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

// PointEligibilitySource distinguishes a governed decision, an explicit
// withdrawal of an unsigned initial selection, and an administrator action.
type PointEligibilitySource string

const (
	PointEligibilityAdministrator      PointEligibilitySource = "administrator"
	PointEligibilityGovernedSelection  PointEligibilitySource = "governed_selection"
	PointEligibilityMerchantWithdrawal PointEligibilitySource = "merchant_withdrawal"
)

// PointEligibilityEvent is a durable BNPL authorization (operator or system-policy receipt), not a Merchant observation.
type PointEligibilityEvent struct {
	Scope      PointEligibilityScope
	Status     EligibilityStatus
	Source     PointEligibilitySource
	Revision   int64
	Actor      SubjectID
	CommandID  uuid.UUID
	OccurredAt time.Time
}
