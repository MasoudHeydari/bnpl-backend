package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

// MerchantParticipationRequestListFilter narrows a participation request listing.
type MerchantParticipationRequestListFilter struct {
	// Status keeps only requests in this status when set.
	Status model.MerchantParticipationRequestStatus

	// ExternalMerchantID keeps only requests of this merchant when set.
	ExternalMerchantID *model.ExternalMerchantID
}

// CreateMerchantParticipationRequestParams carries the immutable submission
// facts of a new participation request. The created request starts in
// submitted status.
type CreateMerchantParticipationRequestParams struct {
	// ExternalMerchantID is the Merchant Service merchant identity.
	ExternalMerchantID model.ExternalMerchantID

	// MerchantProfileID is the BNPL merchant profile when one already exists.
	MerchantProfileID *model.MerchantProfileID

	// SubmittedBy is the merchant panel subject or admin who submitted.
	SubmittedBy model.SubjectID

	// ActorKind tells whether the merchant or an admin submitted.
	ActorKind model.MerchantParticipationActorKind

	// CommandID is the idempotent command identity of the submission.
	CommandID uuid.UUID

	// IdempotencyKey is the caller-supplied idempotency key.
	IdempotencyKey string

	// IdempotencyFingerprint is the canonical payload fingerprint.
	IdempotencyFingerprint string

	// MerchantReferenceSnapshot freezes Merchant Service facts at submit time.
	MerchantReferenceSnapshot json.RawMessage

	// Payload is the merchant-requested commercial scope.
	Payload model.MerchantParticipationRequestPayload

	// CreatedAt is the submission time.
	CreatedAt time.Time
}

// UpdateMerchantParticipationRequestReviewParams carries a review outcome.
type UpdateMerchantParticipationRequestReviewParams struct {
	// ID identifies the request being reviewed.
	ID model.MerchantParticipationRequestID

	// Status is the new lifecycle status.
	Status model.MerchantParticipationRequestStatus

	// MerchantProfileID binds the BNPL merchant profile when set.
	MerchantProfileID *model.MerchantProfileID

	// ReviewNotes are the reviewer notes.
	ReviewNotes string

	// LastDecisionID is the governed decision recorded for the outcome.
	LastDecisionID *model.DecisionID

	// ReviewedBy is the reviewer; nil for applicant-initiated withdrawal.
	ReviewedBy *model.SubjectID

	// ReviewedAt is when the reviewer acted; nil for withdrawal.
	ReviewedAt *time.Time

	// UpdatedAt is the modification time.
	UpdatedAt time.Time
}

// MerchantParticipationRequestQueryer defines read-only participation request
// operations.
type MerchantParticipationRequestQueryer interface {
	// GetByID returns the request identified by id.
	GetByID(
		ctx context.Context,
		id model.MerchantParticipationRequestID,
	) (model.MerchantParticipationRequest, error)

	// GetByIdempotencyKey returns the request created with the idempotency key.
	GetByIdempotencyKey(
		ctx context.Context,
		idempotencyKey string,
	) (model.MerchantParticipationRequest, error)

	// GetByCommandID returns the request created by the command.
	GetByCommandID(
		ctx context.Context,
		commandID uuid.UUID,
	) (model.MerchantParticipationRequest, error)

	// ListByExternalMerchantID returns a merchant's requests ordered by
	// created_at DESC, id DESC using keyset pagination.
	//
	// An empty result is not an error.
	ListByExternalMerchantID(
		ctx context.Context,
		externalMerchantID model.ExternalMerchantID,
		page pagination.KeysetRequest,
	) ([]model.MerchantParticipationRequest, error)

	// List returns requests matching the filter ordered by created_at DESC,
	// id DESC using keyset pagination for the admin review queue.
	//
	// An empty result is not an error.
	List(
		ctx context.Context,
		filter MerchantParticipationRequestListFilter,
		page pagination.KeysetRequest,
	) ([]model.MerchantParticipationRequest, error)

	// FindOpenByExternalMerchantID returns the merchant's open (submitted or
	// under_review) request. It reports resource-not-found when none exists.
	FindOpenByExternalMerchantID(
		ctx context.Context,
		externalMerchantID model.ExternalMerchantID,
	) (model.MerchantParticipationRequest, error)
}

// MerchantParticipationRequestConnQueryer exposes participation request
// operations on a connection.
type MerchantParticipationRequestConnQueryer interface {
	// MerchantParticipationRequestQueryer provides shared query operations.
	MerchantParticipationRequestQueryer
}

// MerchantParticipationRequestTxQueryer exposes transaction-scoped
// participation request operations.
type MerchantParticipationRequestTxQueryer interface {
	// MerchantParticipationRequestQueryer provides shared query operations.
	MerchantParticipationRequestQueryer

	// Create stores a new submitted request inside the current transaction.
	// A duplicate command id or idempotency key is reported as a conflict.
	Create(
		ctx context.Context,
		params CreateMerchantParticipationRequestParams,
	) (model.MerchantParticipationRequest, error)

	// LockByID returns the request and locks it for state changes.
	LockByID(
		ctx context.Context,
		id model.MerchantParticipationRequestID,
	) (model.MerchantParticipationRequest, error)

	// UpdateReview records a review outcome (status, notes, reviewer, decision,
	// optional merchant profile binding) and returns the updated row.
	UpdateReview(
		ctx context.Context,
		params UpdateMerchantParticipationRequestReviewParams,
	) (model.MerchantParticipationRequest, error)
}

// MerchantParticipationRequest persists BNPL-owned merchant participation
// requests.
type MerchantParticipationRequest interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) MerchantParticipationRequestConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) MerchantParticipationRequestTxQueryer
}
