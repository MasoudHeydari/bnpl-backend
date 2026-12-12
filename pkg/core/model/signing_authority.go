package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// SigningAuthorityID is the internal BNPL primary key for a Signing Authority record.
type SigningAuthorityID uuid.UUID

// ParseSigningAuthorityID parses a SigningAuthorityID from its canonical string form.
func ParseSigningAuthorityID(value string) (SigningAuthorityID, error) {
	const op = "model.ParseSigningAuthorityID"

	id, err := uuid.Parse(value)
	if err != nil {
		return SigningAuthorityID{}, fmt.Errorf("%s: %w", op, err)
	}

	return SigningAuthorityID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id SigningAuthorityID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical signing authority id identifier.
func (id SigningAuthorityID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this signing authority id identifier is unset.
func (id SigningAuthorityID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id SigningAuthorityID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *SigningAuthorityID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = SigningAuthorityID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *SigningAuthorityID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = SigningAuthorityID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id SigningAuthorityID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

var (
	// ErrInvalidSigningAuthorityStatus is returned when a signing authority
	// status is unknown.
	ErrInvalidSigningAuthorityStatus = errors.New("invalid signing authority status")

	// ErrInvalidSigningAuthority is returned when a signing authority violates
	// domain rules.
	ErrInvalidSigningAuthority = errors.New("invalid signing authority")
)

// SigningAuthorityStatus identifies the review state of a Signing Authority.
type SigningAuthorityStatus string

const (
	// PendingReviewSigningAuthorityStatus indicates the evidence awaits review.
	PendingReviewSigningAuthorityStatus SigningAuthorityStatus = "pending_review"

	// ApprovedSigningAuthorityStatus indicates a reviewer accepted the
	// evidence; the subject may sign for the party within the validity window.
	ApprovedSigningAuthorityStatus SigningAuthorityStatus = "approved"

	// RejectedSigningAuthorityStatus is a terminal state: the evidence was rejected.
	RejectedSigningAuthorityStatus SigningAuthorityStatus = "rejected"

	// ExpiredSigningAuthorityStatus is a terminal state: the validity window ended.
	ExpiredSigningAuthorityStatus SigningAuthorityStatus = "expired"

	// RevokedSigningAuthorityStatus is a terminal state: the authority was withdrawn.
	RevokedSigningAuthorityStatus SigningAuthorityStatus = "revoked"
)

var signingAuthorityStatusTransitions = newStatusTransitionTable(
	"signing authority status",
	map[SigningAuthorityStatus][]SigningAuthorityStatus{
		PendingReviewSigningAuthorityStatus: {
			ExpiredSigningAuthorityStatus,
			ApprovedSigningAuthorityStatus,
			RejectedSigningAuthorityStatus,
			RevokedSigningAuthorityStatus,
		},
		ApprovedSigningAuthorityStatus: {
			ExpiredSigningAuthorityStatus,
			RevokedSigningAuthorityStatus,
		},
	},
	[]SigningAuthorityStatus{
		RejectedSigningAuthorityStatus,
		ExpiredSigningAuthorityStatus,
		RevokedSigningAuthorityStatus,
	},
)

// IsValid reports whether the status is known by the domain.
func (s SigningAuthorityStatus) IsValid() bool { return signingAuthorityStatusTransitions.isValid(s) }

// CanTransitionTo reports whether the status may change to next.
func (s SigningAuthorityStatus) CanTransitionTo(next SigningAuthorityStatus) bool {
	return signingAuthorityStatusTransitions.canTransitionTo(s, next)
}

// ValidateTransitionTo returns an error when the status may not change to next.
func (s SigningAuthorityStatus) ValidateTransitionTo(next SigningAuthorityStatus) error {
	return signingAuthorityStatusTransitions.validateTransitionTo(s, next)
}

// IsTerminal reports whether the status is terminal.
func (s SigningAuthorityStatus) IsTerminal() bool {
	return signingAuthorityStatusTransitions.isTerminal(s)
}

// String returns the wire/database status value.
func (s SigningAuthorityStatus) String() string { return string(s) }

// SigningAuthority is reviewed evidence that an authenticated subject may sign
// agreements on behalf of a merchant or business partner.
//
// Authentication, Authorization, and Signing Authority are distinct: being
// logged in (or holding a panel role) never implies the legal power to sign.
type SigningAuthority struct {
	// ID is the internal BNPL primary key.
	ID SigningAuthorityID `db:"id" json:"id"`

	// SubjectID is the Identity Service subject of the prospective signer.
	SubjectID SubjectID `db:"subject_id" json:"subject_id"`

	// PartyType tells whether PartyID is a merchant profile or business partner.
	PartyType AgreementPartyType `db:"party_type" json:"party_type"`

	// PartyID is merchant_profiles.id or business_partners.id depending on
	// PartyType. It is polymorphic by design and therefore a raw UUID.
	PartyID uuid.UUID `db:"party_id" json:"party_id"`

	// Title is the signer's role in the party (for example "CEO").
	Title string `db:"title" json:"title"`

	// AuthorityScope describes what the signer may sign.
	AuthorityScope string `db:"authority_scope" json:"authority_scope"`

	// Scope is the immutable versioned legal scope; legacy free text is not authority.
	Scope          json.RawMessage     `db:"scope" json:"scope" swaggertype:"object"`
	EvidenceSHA256 string              `db:"evidence_sha256" json:"evidence_sha256,omitempty"`
	EvidenceSource string              `db:"evidence_source" json:"evidence_source,omitempty"`
	SubmittedBy    *SubjectID          `db:"submitted_by" json:"submitted_by,omitempty"`
	ValidatedBy    *SubjectID          `db:"validated_by" json:"validated_by,omitempty"`
	ValidatedAt    *time.Time          `db:"validated_at" json:"validated_at,omitempty"`
	SupersedesID   *SigningAuthorityID `db:"supersedes_id" json:"supersedes_id,omitempty"`

	// ValidFrom and ValidTo bound the period the authority is valid. A nil
	// ValidTo means open-ended.
	ValidFrom time.Time  `db:"valid_from" json:"valid_from"`
	ValidTo   *time.Time `db:"valid_to" json:"valid_to,omitempty"`

	// EvidenceReference is a human-readable reference to the supporting document.
	EvidenceReference string `db:"evidence_reference" json:"evidence_reference"`

	// EvidenceStorageKey locates the supporting document in object storage.
	EvidenceStorageKey string `db:"evidence_storage_key" json:"-"`

	// Status is the review state.
	Status SigningAuthorityStatus `db:"status" json:"status"`

	// ReviewedBy is the reviewer who last decided on the evidence.
	ReviewedBy *SubjectID `db:"reviewed_by" json:"reviewed_by,omitempty"`

	// ReviewedAt is when the evidence was last reviewed.
	ReviewedAt *time.Time `db:"reviewed_at" json:"reviewed_at,omitempty"`

	// LastDecisionID is the governed decision that last changed this authority.
	LastDecisionID *DecisionID `db:"last_decision_id" json:"last_decision_id,omitempty"`

	// CreatedAt is when the record was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the record last changed.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// MaxSigningAuthorityTextRunes bounds the free-text fields of a signing authority.
const MaxSigningAuthorityTextRunes = 500

// Validate checks the structural invariants of a signing authority.
func (a SigningAuthority) Validate() error {
	const op = "model.SigningAuthority.Validate"

	if a.SubjectID.IsZero() {
		return fmt.Errorf("%s: %w: subject id is required", op, ErrInvalidSigningAuthority)
	}

	if !a.PartyType.IsValid() {
		return fmt.Errorf("%s: %w: %q", op, ErrInvalidAgreementPartyType, a.PartyType)
	}

	if a.PartyID == uuid.Nil {
		return fmt.Errorf("%s: %w: party id is required", op, ErrInvalidSigningAuthority)
	}

	if utf8.RuneCountInString(a.Title) > MaxSigningAuthorityTextRunes ||
		utf8.RuneCountInString(a.AuthorityScope) > MaxSigningAuthorityTextRunes ||
		utf8.RuneCountInString(a.EvidenceReference) > MaxSigningAuthorityTextRunes {
		return fmt.Errorf("%s: %w: text field is too long", op, ErrInvalidSigningAuthority)
	}

	if a.ValidFrom.IsZero() {
		return fmt.Errorf("%s: %w: valid from is required", op, ErrInvalidSigningAuthority)
	}

	if a.ValidTo != nil && !a.ValidTo.After(a.ValidFrom) {
		return fmt.Errorf("%s: %w: valid to must be after valid from", op, ErrInvalidSigningAuthority)
	}

	if !a.Status.IsValid() {
		return fmt.Errorf("%s: %w: %q", op, ErrInvalidSigningAuthorityStatus, a.Status)
	}

	if a.Status == ApprovedSigningAuthorityStatus &&
		strings.TrimSpace(a.EvidenceReference) == "" &&
		strings.TrimSpace(a.EvidenceStorageKey) == "" {
		return fmt.Errorf("%s: %w: approved authority requires evidence", op, ErrInvalidSigningAuthority)
	}

	return nil
}

// IsValidAt reports whether the authority is approved and at lies inside its
// validity window (ValidFrom inclusive, ValidTo exclusive).
func (a SigningAuthority) IsValidAt(at time.Time) bool {
	if a.Status != ApprovedSigningAuthorityStatus {
		return false
	}

	if at.Before(a.ValidFrom) {
		return false
	}

	return a.ValidTo == nil || at.Before(*a.ValidTo)
}

// CoversParty reports whether the authority speaks for the given party.
func (a SigningAuthority) CoversParty(partyType AgreementPartyType, partyID uuid.UUID) bool {
	return a.PartyType == partyType && a.PartyID == partyID
}

// HasPartyBinding establishes a current party relationship, not power to sign.
func (a SigningAuthority) HasPartyBinding(
	subject SubjectID,
	partyType AgreementPartyType,
	partyID uuid.UUID,
	at time.Time,
) bool {
	return a.SubjectID == subject && a.CoversParty(partyType, partyID) && a.IsValidAt(at)
}
