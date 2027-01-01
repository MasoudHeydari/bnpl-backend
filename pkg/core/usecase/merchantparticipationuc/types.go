package merchantparticipationuc

import (
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// SubmitOutput is the result of a submission.
type SubmitOutput struct {
	// Request is the participation request.
	Request model.MerchantParticipationRequest

	// Replayed reports that the command was already applied and the stored
	// request is returned unchanged.
	Replayed bool
}

// ReviewInput records an approval or rejection.
type ReviewInput struct {
	// Auth is the trusted gateway authentication context of the reviewer.
	Auth permission.AuthContext

	// RequestID identifies the request.
	RequestID model.MerchantParticipationRequestID

	// CommandID makes the review idempotent.
	CommandID uuid.UUID

	// ReasonCodes are optional stable reason codes added to the Decision. A
	// rejection without codes records the generic rejection reason.
	ReasonCodes []string

	// Notes are reviewer notes. Required for rejection.
	Notes string
}

// ReviewOutput is the result of a review command.
type ReviewOutput struct {
	// Request is the participation request after the command.
	Request model.MerchantParticipationRequest

	// Decision records approval, rejection, activation, or suspension. It is nil for
	// StartReview.
	Decision *model.Decision

	// MerchantProfile is the BNPL merchant profile created or linked by
	// Approve or updated by Activate/Suspend. Approval never activates credit sales.
	MerchantProfile *model.MerchantProfile

	// Replayed reports that the command was already applied.
	Replayed bool
}
