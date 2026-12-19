package merchantparticipationuc

import (
	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// SubmitInput is a merchant-authenticated participation submission.
//
// The merchant identity is derived from Auth (ExternalMerchantID from the
// gateway subject). There is intentionally no merchant id field: a merchant id
// supplied in a request body must never be trusted.
type SubmitInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext

	// CommandID makes the submission idempotent.
	CommandID uuid.UUID

	// IdempotencyKey is an optional caller-supplied key. Empty derives the key
	// from CommandID.
	IdempotencyKey string

	// Payload is the requested commercial scope.
	Payload model.MerchantParticipationRequestPayload
}

// AdminProxySubmitInput is an administrator submission on behalf of a merchant.
//
// It is a separate flow from SubmitInput: the request records actor_kind=admin
// and the real admin subject as the submitter. The target merchant is named
// explicitly because the admin's own subject is not a merchant identity.
type AdminProxySubmitInput struct {
	// Auth is the trusted gateway authentication context of the administrator.
	Auth permission.AuthContext

	// ExternalMerchantID is the merchant the admin submits for.
	ExternalMerchantID model.ExternalMerchantID

	// CommandID makes the submission idempotent.
	CommandID uuid.UUID

	// IdempotencyKey is an optional caller-supplied key. Empty derives the key
	// from CommandID.
	IdempotencyKey string

	// Payload is the requested commercial scope.
	Payload model.MerchantParticipationRequestPayload
}

// SubmitOutput is the result of a submission.
type SubmitOutput struct {
	// Request is the participation request.
	Request model.MerchantParticipationRequest

	// Replayed reports that the command was already applied and the stored
	// request is returned unchanged.
	Replayed bool
}

// StartReviewInput picks a request up for review.
type StartReviewInput struct {
	// CommandID is retained across retries of this command.
	CommandID uuid.UUID

	// Auth is the trusted gateway authentication context of the reviewer.
	Auth permission.AuthContext

	// RequestID identifies the request.
	RequestID model.MerchantParticipationRequestID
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

// GetInput identifies one request visible to the authenticated merchant.
type GetInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext

	// RequestID identifies the request.
	RequestID model.MerchantParticipationRequestID
}

// ListMineInput lists the authenticated merchant's requests.
type ListMineInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext

	// Page is the keyset pagination request.
	Page pagination.KeysetRequest
}

// AdminListInput lists requests for the admin review queue.
type AdminListInput struct {
	// Filter narrows the listing.
	Filter repo.MerchantParticipationRequestListFilter

	// Page is the keyset pagination request.
	Page pagination.KeysetRequest
}
