package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CreateSigningAuthorityParams carries the facts of a new signing authority.
// The created authority starts in pending_review status.
type CreateSigningAuthorityParams struct {
	// SubjectID is the Identity Service subject of the prospective signer.
	SubjectID model.SubjectID

	// PartyType tells whether PartyID is a merchant profile or business partner.
	PartyType model.AgreementPartyType

	// PartyID is merchant_profiles.id or business_partners.id per PartyType.
	PartyID uuid.UUID

	// Title is the signer's role in the party.
	Title string

	// AuthorityScope describes what the signer may sign.
	AuthorityScope string
	Scope          json.RawMessage
	EvidenceSHA256 string
	EvidenceSource string
	SubmittedBy    *model.SubjectID
	SupersedesID   *model.SigningAuthorityID

	// ValidFrom and ValidTo bound the authority; a nil ValidTo is open-ended.
	ValidFrom time.Time
	ValidTo   *time.Time

	// EvidenceReference and EvidenceStorageKey reference the supporting document.
	EvidenceReference  string
	EvidenceStorageKey string

	// CreatedAt is the creation time.
	CreatedAt time.Time
}

// UpdateSigningAuthorityDetailsParams carries editable evidence details.
type UpdateSigningAuthorityDetailsParams struct {
	// ID identifies the authority.
	ID model.SigningAuthorityID

	// Title is the signer's role in the party.
	Title string

	// AuthorityScope describes what the signer may sign.
	AuthorityScope string

	// ValidTo bounds the authority; nil is open-ended.
	ValidTo *time.Time

	// EvidenceReference and EvidenceStorageKey reference the supporting document.
	EvidenceReference  string
	EvidenceStorageKey string

	// UpdatedAt is the modification time.
	UpdatedAt time.Time
}

// UpdateSigningAuthorityReviewParams carries a review outcome.
type UpdateSigningAuthorityReviewParams struct {
	// ID identifies the authority.
	ID model.SigningAuthorityID

	// ValidateEvidence records a one-time completed verification without approving.
	ValidateEvidence bool

	// Status is the new review status.
	Status model.SigningAuthorityStatus

	// ReviewedBy is the reviewer.
	ReviewedBy model.SubjectID

	// ReviewedAt is when the reviewer acted.
	ReviewedAt time.Time

	// LastDecisionID is the governed decision recorded for the outcome.
	LastDecisionID *model.DecisionID

	// UpdatedAt is the modification time.
	UpdatedAt time.Time
}

// SigningAuthorityQueryer defines read-only signing authority operations.
type SigningAuthorityQueryer interface {
	// GetByID returns the signing authority identified by id.
	GetByID(
		ctx context.Context,
		id model.SigningAuthorityID,
	) (model.SigningAuthority, error)

	// ListByParty returns the authorities of one party ordered by created_at
	// DESC, id DESC. A zero status keeps every status.
	//
	// An empty result is not an error.
	ListByParty(
		ctx context.Context,
		partyType model.AgreementPartyType,
		partyID uuid.UUID,
		status model.SigningAuthorityStatus,
	) ([]model.SigningAuthority, error)

	// ListBySubject returns the authorities of one signer subject ordered by
	// created_at DESC, id DESC. A zero status keeps every status.
	//
	// An empty result is not an error.
	ListBySubject(
		ctx context.Context,
		subjectID model.SubjectID,
		status model.SigningAuthorityStatus,
	) ([]model.SigningAuthority, error)

	// FindApprovedForSigner returns an approved authority that lets subject
	// sign for the party at the instant (inside its validity window). It
	// reports resource-not-found when none exists.
	FindApprovedForSigner(
		ctx context.Context,
		subjectID model.SubjectID,
		partyType model.AgreementPartyType,
		partyID uuid.UUID,
		at time.Time,
	) (model.SigningAuthority, error)
}

// SigningAuthorityConnQueryer exposes signing authority operations on a connection.
type SigningAuthorityConnQueryer interface {
	// SigningAuthorityQueryer provides shared query operations.
	SigningAuthorityQueryer
}

// SigningAuthorityTxQueryer exposes transaction-scoped signing authority operations.
type SigningAuthorityTxQueryer interface {
	// SigningAuthorityQueryer provides shared query operations.
	SigningAuthorityQueryer

	// Create stores a new pending_review authority inside the current transaction.
	Create(
		ctx context.Context,
		params CreateSigningAuthorityParams,
	) (model.SigningAuthority, error)

	// LockByID returns the authority and locks it for state changes.
	LockByID(
		ctx context.Context,
		id model.SigningAuthorityID,
	) (model.SigningAuthority, error)

	// UpdateDetails changes editable evidence details and returns the updated row.
	UpdateDetails(
		ctx context.Context,
		params UpdateSigningAuthorityDetailsParams,
	) (model.SigningAuthority, error)

	// UpdateReview records a review outcome and returns the updated row.
	UpdateReview(
		ctx context.Context,
		params UpdateSigningAuthorityReviewParams,
	) (model.SigningAuthority, error)
}

// SigningAuthority persists reviewed signing authority evidence.
type SigningAuthority interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) SigningAuthorityConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) SigningAuthorityTxQueryer
}
