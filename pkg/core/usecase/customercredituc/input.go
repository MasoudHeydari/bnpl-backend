package customercredituc

import "github.com/parstis/bnpl-backend/pkg/core/model"

// AssignInitialLimitInput carries the authenticated Identity subject and mobile
// used to resolve the Customer Reference Service customer before assigning an
// initial credit limit.
type AssignInitialLimitInput struct {
	// SubjectID is the Identity Service subject from x-auth-subject-id
	// (customer_profiles.external_subject_id).
	SubjectID model.SubjectID

	// CreditKind is optional on the existing endpoint. Empty means pay-in-four;
	// monthly credit must be provisioned into a different CreditAccount.
	CreditKind model.CreditKind
}
