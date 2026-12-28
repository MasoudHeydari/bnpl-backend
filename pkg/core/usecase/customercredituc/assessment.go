package customercredituc

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// InitialLimitAssessmentResult carries assessed initial limit decision material.
type InitialLimitAssessmentResult struct {
	// Outcome is the assessed decision outcome.
	Outcome model.DecisionOutcome

	// AmountMinor is the amount in minor currency units.
	AmountMinor uint64
	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency
	// ValidFor is how long an approved limit remains valid from assignment.
	ValidFor time.Duration

	// PolicyID identifies the assessment policy.
	PolicyID string
	// PolicyVersion is the assessment policy version.
	PolicyVersion string
	// ReasonCodes lists policy reason codes for the assessment.
	ReasonCodes []string
}
