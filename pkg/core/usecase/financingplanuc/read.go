package financingplanuc

import (
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const (
	// DefaultListLimit is the page size used when ListInput.Limit is zero.
	DefaultListLimit = 50

	// MaxListLimit is the largest accepted page size.
	MaxListLimit = 100
)

// PlanDetail is a plan together with all of its versions.
type PlanDetail struct {
	// Plan is the plan identity and lifecycle.
	Plan model.FinancingPlan `json:"plan"`

	// Versions lists every version ordered by version number. It is never nil.
	Versions []model.FinancingPlanVersion `json:"versions"`
}
