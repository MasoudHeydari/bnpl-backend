package customercredituc

import (
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// SummaryStatus is a REST-facing credit summary state distinct from persisted limit status.
type SummaryStatus string

const (
	// SummaryStatusActive indicates a current, usable credit limit assignment.
	SummaryStatusActive SummaryStatus = "active"

	// SummaryStatusNotAssigned indicates no credit limit has been assigned yet
	// (credit assessment has not completed). This is not an assessed zero balance.
	SummaryStatusNotAssigned SummaryStatus = "not_assigned"

	// SummaryStatusExpired indicates a historical limit exists but is not currently usable.
	SummaryStatusExpired SummaryStatus = "expired"
)

// Input identifies the authenticated customer via gateway subject + mobile for credit summary.
type Input struct {
	// SubjectID is the Identity Service subject from x-auth-subject-id
	// (customer_profiles.external_subject_id).
	SubjectID model.SubjectID

	// CreditKind requests one product only; empty keeps legacy pay-in-four.
	CreditKind model.CreditKind
}

// Output carries the customer's current BNPL credit summary.
type CreditUsage struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}
