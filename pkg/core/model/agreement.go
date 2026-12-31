package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// AgreementID is the internal BNPL primary key for an Agreement instance.
// Agreements are distinct from customer purchase contracts (ContractID).
type AgreementID uuid.UUID

// ParseAgreementID parses a AgreementID from its canonical string form.
func ParseAgreementID(value string) (AgreementID, error) {
	const op = "model.ParseAgreementID"

	id, err := uuid.Parse(value)
	if err != nil {
		return AgreementID{}, fmt.Errorf("%s: %w", op, err)
	}

	return AgreementID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id AgreementID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical agreement id identifier.
func (id AgreementID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this agreement id identifier is unset.
func (id AgreementID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id AgreementID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *AgreementID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = AgreementID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *AgreementID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = AgreementID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id AgreementID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// AgreementTemplateID is the internal BNPL primary key for an Agreement Template.
type AgreementTemplateID uuid.UUID

// ParseAgreementTemplateID parses a AgreementTemplateID from its canonical string form.
func ParseAgreementTemplateID(value string) (AgreementTemplateID, error) {
	const op = "model.ParseAgreementTemplateID"

	id, err := uuid.Parse(value)
	if err != nil {
		return AgreementTemplateID{}, fmt.Errorf("%s: %w", op, err)
	}

	return AgreementTemplateID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id AgreementTemplateID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical agreement template id identifier.
func (id AgreementTemplateID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this agreement template id identifier is unset.
func (id AgreementTemplateID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id AgreementTemplateID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *AgreementTemplateID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = AgreementTemplateID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *AgreementTemplateID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = AgreementTemplateID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id AgreementTemplateID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// AgreementTemplateVersionID is the internal BNPL primary key for one version of an
// Agreement Template.
type AgreementTemplateVersionID uuid.UUID

// ParseAgreementTemplateVersionID parses a AgreementTemplateVersionID from its canonical string form.
func ParseAgreementTemplateVersionID(value string) (AgreementTemplateVersionID, error) {
	const op = "model.ParseAgreementTemplateVersionID"

	id, err := uuid.Parse(value)
	if err != nil {
		return AgreementTemplateVersionID{}, fmt.Errorf("%s: %w", op, err)
	}

	return AgreementTemplateVersionID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id AgreementTemplateVersionID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical agreement template version id identifier.
func (id AgreementTemplateVersionID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this agreement template version id identifier is unset.
func (id AgreementTemplateVersionID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id AgreementTemplateVersionID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *AgreementTemplateVersionID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = AgreementTemplateVersionID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *AgreementTemplateVersionID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = AgreementTemplateVersionID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id AgreementTemplateVersionID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// AgreementAcceptanceID is the internal BNPL primary key for one signer acceptance of an
// Agreement.
type AgreementAcceptanceID uuid.UUID

// ParseAgreementAcceptanceID parses a AgreementAcceptanceID from its canonical string form.
func ParseAgreementAcceptanceID(value string) (AgreementAcceptanceID, error) {
	const op = "model.ParseAgreementAcceptanceID"

	id, err := uuid.Parse(value)
	if err != nil {
		return AgreementAcceptanceID{}, fmt.Errorf("%s: %w", op, err)
	}

	return AgreementAcceptanceID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id AgreementAcceptanceID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical agreement acceptance id identifier.
func (id AgreementAcceptanceID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this agreement acceptance id identifier is unset.
func (id AgreementAcceptanceID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id AgreementAcceptanceID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *AgreementAcceptanceID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = AgreementAcceptanceID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *AgreementAcceptanceID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = AgreementAcceptanceID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id AgreementAcceptanceID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

var (
	// ErrInvalidAgreementType is returned when an agreement type is unknown.
	ErrInvalidAgreementType = errors.New("invalid agreement type")

	// ErrInvalidAgreementStatus is returned when an agreement status is unknown.
	ErrInvalidAgreementStatus = errors.New("invalid agreement status")

	// ErrInvalidAgreementTemplateStatus is returned when an agreement
	// template status is unknown.
	ErrInvalidAgreementTemplateStatus = errors.New("invalid agreement template status")

	// ErrInvalidAgreementPartyType is returned when an agreement party type is
	// unknown.
	ErrInvalidAgreementPartyType = errors.New("invalid agreement party type")

	// ErrInvalidAgreement is returned when an agreement violates domain rules.
	ErrInvalidAgreement = errors.New("invalid agreement")

	// ErrInvalidAgreementTemplate is returned when an agreement template
	// violates domain rules.
	ErrInvalidAgreementTemplate = errors.New("invalid agreement template")

	// ErrAgreementTemplateVersionImmutable is returned when a published
	// template version would be changed or published again.
	ErrAgreementTemplateVersionImmutable = errors.New("published agreement template version is immutable")

	// ErrInvalidAgreementAcceptance is returned when an acceptance violates
	// domain rules.
	ErrInvalidAgreementAcceptance = errors.New("invalid agreement acceptance")
)

// agreementSHA256Pattern matches a lowercase hex SHA-256 digest.
var agreementSHA256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// AgreementPartyType identifies which kind of party an agreement binds, and
// which kind of party a signing authority speaks for.
type AgreementPartyType string

const (
	// MerchantAgreementPartyType binds a merchant (MerchantProfileID).
	MerchantAgreementPartyType AgreementPartyType = "merchant"

	// BusinessPartnerAgreementPartyType binds a business partner
	// (BusinessPartnerID).
	BusinessPartnerAgreementPartyType AgreementPartyType = "business_partner"
)

// IsValid reports whether the party type is known by the domain.
func (t AgreementPartyType) IsValid() bool {
	return t == MerchantAgreementPartyType || t == BusinessPartnerAgreementPartyType
}

// String returns the wire/database party type value.
func (t AgreementPartyType) String() string { return string(t) }

// AgreementType identifies the legal purpose of an agreement.
type AgreementType string

const (
	// MerchantCooperationAgreementType is the cooperation agreement a merchant
	// must hold before credit sales can be activated.
	MerchantCooperationAgreementType AgreementType = "merchant_cooperation"

	MerchantMasterAgreementType                 AgreementType = "merchant_master"
	AcceptancePointCommercialAnnexAgreementType AgreementType = "acceptance_point_commercial_annex"

	// OrganizationalCreditGuaranteeAgreementType is the guarantee a business
	// partner gives for the organizational credit of its members.
	OrganizationalCreditGuaranteeAgreementType AgreementType = "organizational_credit_guarantee"
)

// IsValid reports whether the agreement type is known by the domain.
func (t AgreementType) IsValid() bool {
	return t == MerchantCooperationAgreementType || t == OrganizationalCreditGuaranteeAgreementType || t.IsMerchantOnboardingV1()
}

// IsMerchantOnboardingV1 reports whether the agreement uses a new legal scope.
func (t AgreementType) IsMerchantOnboardingV1() bool {
	return t == MerchantMasterAgreementType || t == AcceptancePointCommercialAnnexAgreementType
}

// PartyType returns the party type that may enter an agreement of this type.
// It returns the empty value for an unknown agreement type.
func (t AgreementType) PartyType() AgreementPartyType {
	switch t {
	case MerchantCooperationAgreementType, MerchantMasterAgreementType, AcceptancePointCommercialAnnexAgreementType:
		return MerchantAgreementPartyType

	case OrganizationalCreditGuaranteeAgreementType:
		return BusinessPartnerAgreementPartyType

	default:
		return ""
	}
}

// String returns the wire/database agreement type value.
func (t AgreementType) String() string { return string(t) }

// AgreementTemplateStatus identifies the lifecycle state of an Agreement
// Template.
type AgreementTemplateStatus string

const (
	// DraftAgreementTemplateStatus is a template that was never activated.
	DraftAgreementTemplateStatus AgreementTemplateStatus = "draft"

	// ActiveAgreementTemplateStatus is a template with a published current
	// version.
	ActiveAgreementTemplateStatus AgreementTemplateStatus = "active"

	// RetiredAgreementTemplateStatus is a terminal state; the template stays
	// readable for history but can no longer be used for new agreements.
	RetiredAgreementTemplateStatus AgreementTemplateStatus = "retired"
)

// IsValid reports whether the status is known by the domain.
func (s AgreementTemplateStatus) IsValid() bool {
	switch s {
	case DraftAgreementTemplateStatus, ActiveAgreementTemplateStatus, RetiredAgreementTemplateStatus:
		return true

	default:
		return false
	}
}

// String returns the wire/database status value.
func (s AgreementTemplateStatus) String() string { return string(s) }

// AgreementTemplate is the stable identity of a reusable agreement document.
// Its HTML body lives in immutable AgreementTemplateVersion rows; CurrentVersion
// selects the version new agreements should use (0 until first activation).
type AgreementTemplate struct {
	// ID is the internal BNPL primary key.
	ID AgreementTemplateID `db:"id" json:"id"`

	// Code is the unique, stable machine code of the template.
	Code string `db:"code" json:"code"`

	// AgreementType is the legal purpose agreements built from it serve.
	AgreementType AgreementType `db:"agreement_type" json:"agreement_type"`

	// Name is the human-readable template name.
	Name string `db:"name" json:"name"`

	// Status is the lifecycle state.
	Status AgreementTemplateStatus `db:"status" json:"status"`

	// CurrentVersion is the activated published version number; 0 means none.
	CurrentVersion int `db:"current_version" json:"current_version"`

	// CreatedBy is the administrator who created the template.
	CreatedBy SubjectID `db:"created_by" json:"created_by"`

	// CreatedAt is when the template was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the template last changed.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// Validate checks the structural invariants of a template.
func (t AgreementTemplate) Validate() error {
	const op = "model.AgreementTemplate.Validate"

	err := ValidateFinancingPlanCode(t.Code)
	if err != nil {
		return fmt.Errorf("%s: %w: template code: %w", op, ErrInvalidAgreementTemplate, err)
	}

	if !t.AgreementType.IsValid() {
		return fmt.Errorf("%s: %w: %q", op, ErrInvalidAgreementType, t.AgreementType)
	}

	trimmed := strings.TrimSpace(t.Name)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > 200 {
		return fmt.Errorf("%s: %w: name must be 1 to 200 characters", op, ErrInvalidAgreementTemplate)
	}

	if !t.Status.IsValid() {
		return fmt.Errorf("%s: %w: %q", op, ErrInvalidAgreementTemplateStatus, t.Status)
	}

	if t.CurrentVersion < 0 {
		return fmt.Errorf("%s: %w: current version must not be negative", op, ErrInvalidAgreementTemplate)
	}

	if t.Status == ActiveAgreementTemplateStatus && t.CurrentVersion <= 0 {
		return fmt.Errorf("%s: %w: active template requires a current version", op, ErrInvalidAgreementTemplate)
	}

	if t.CreatedBy.IsZero() {
		return fmt.Errorf("%s: %w: created by is required", op, ErrInvalidAgreementTemplate)
	}

	return nil
}

// AgreementTemplateVersion is one version of an Agreement Template body.
//
// A version is created as an unpublished draft and becomes immutable when it
// is published; the PDF renderer only uses published versions.
type AgreementTemplateVersion struct {
	// ID is the internal BNPL primary key.
	ID AgreementTemplateVersionID `db:"id" json:"id"`

	// TemplateID is the owning template.
	TemplateID AgreementTemplateID `db:"template_id" json:"template_id"`

	// Version is the monotonically increasing version number within the template.
	Version int `db:"version" json:"version"`

	// HTMLBody is the versioned HTML used by the PDF renderer.
	HTMLBody string `db:"html_body" json:"-"`

	// PublishedAt is when the version became immutable; nil while a draft.
	PublishedAt *time.Time `db:"published_at" json:"published_at,omitempty"`

	// PublishedBy is the administrator who published the version; nil while a draft.
	PublishedBy *SubjectID `db:"published_by" json:"published_by,omitempty"`

	// CreatedBy is the administrator who created the version.
	CreatedBy SubjectID `db:"created_by" json:"created_by"`

	// CreatedAt is when the version was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// IsPublished reports whether the version is immutable.
func (v AgreementTemplateVersion) IsPublished() bool { return v.PublishedAt != nil }

// Validate checks the structural invariants of a template version.
func (v AgreementTemplateVersion) Validate() error {
	const op = "model.AgreementTemplateVersion.Validate"

	if v.TemplateID.IsZero() {
		return fmt.Errorf("%s: %w: template id is required", op, ErrInvalidAgreementTemplate)
	}

	if v.Version <= 0 {
		return fmt.Errorf("%s: %w: version must be positive", op, ErrInvalidAgreementTemplate)
	}

	if strings.TrimSpace(v.HTMLBody) == "" {
		return fmt.Errorf("%s: %w: html body is required", op, ErrInvalidAgreementTemplate)
	}

	if (v.PublishedAt == nil) != (v.PublishedBy == nil) {
		return fmt.Errorf("%s: %w: publication time and publisher must be set together", op, ErrInvalidAgreementTemplate)
	}

	if v.CreatedBy.IsZero() {
		return fmt.Errorf("%s: %w: created by is required", op, ErrInvalidAgreementTemplate)
	}

	return nil
}

// Publish returns the version marked as published by actor at now.
//
// It fails with ErrAgreementTemplateVersionImmutable when the version is
// already published, so publication evidence can never be overwritten.
func (v AgreementTemplateVersion) Publish(
	actor SubjectID,
	now time.Time,
) (AgreementTemplateVersion, error) {
	const op = "model.AgreementTemplateVersion.Publish"

	if v.IsPublished() {
		return AgreementTemplateVersion{}, fmt.Errorf("%s: %w", op, ErrAgreementTemplateVersionImmutable)
	}

	if actor.IsZero() {
		return AgreementTemplateVersion{}, fmt.Errorf("%s: %w: actor is required", op, ErrInvalidAgreementTemplate)
	}

	if now.IsZero() {
		return AgreementTemplateVersion{}, fmt.Errorf("%s: %w: publication time is required", op, ErrInvalidAgreementTemplate)
	}

	v.PublishedAt = &now
	v.PublishedBy = &actor

	return v, nil
}

// AgreementChangeKind declares the legal relationship to a predecessor.
type AgreementChangeKind string

// Supported legal relationships for new agreements.
const (
	InitialAgreementChange     AgreementChangeKind = "initial"
	RenewalAgreementChange     AgreementChangeKind = "renewal"
	ReplacementAgreementChange AgreementChangeKind = "replacement"
	AddendumAgreementChange    AgreementChangeKind = "addendum"
)

// ValidateAgreementChange checks a command's explicit lineage shape. An
// omitted kind denotes an initial agreement only, never automatic replacement.
func ValidateAgreementChange(kind AgreementChangeKind, predecessor *AgreementID) error {
	switch kind {
	case "", InitialAgreementChange:
		if predecessor == nil {
			return nil
		}

	case RenewalAgreementChange, ReplacementAgreementChange, AddendumAgreementChange:
		if predecessor != nil && !predecessor.IsZero() {
			return nil
		}
	}

	return fmt.Errorf("%w: invalid agreement change or predecessor", ErrInvalidAgreement)
}

// AgreementStatus identifies the lifecycle state of an Agreement.
type AgreementStatus string

const (
	// DraftAgreementStatus indicates the agreement was generated but not yet
	// offered for signature.
	DraftAgreementStatus AgreementStatus = "draft"

	// PendingAcceptanceAgreementStatus indicates the agreement awaits the
	// required signer acceptances.
	PendingAcceptanceAgreementStatus AgreementStatus = "pending_acceptance"

	// ActiveAgreementStatus indicates every required acceptance exists and the
	// agreement is in force (subject to its validity window).
	ActiveAgreementStatus AgreementStatus = "active"

	// SuspendedAgreementStatus indicates the agreement is temporarily not in
	// force.
	SuspendedAgreementStatus AgreementStatus = "suspended"

	// ExpiredAgreementStatus is a terminal state: the validity window ended.
	ExpiredAgreementStatus AgreementStatus = "expired"

	// TerminatedAgreementStatus is a terminal state: the agreement was ended.
	TerminatedAgreementStatus AgreementStatus = "terminated"

	// SupersededAgreementStatus preserves a prior agreement that yielded authority.
	SupersededAgreementStatus AgreementStatus = "superseded"
)

var agreementStatusTransitions = newStatusTransitionTable(
	"agreement status",
	map[AgreementStatus][]AgreementStatus{
		DraftAgreementStatus: {
			PendingAcceptanceAgreementStatus,
			TerminatedAgreementStatus,
		},
		PendingAcceptanceAgreementStatus: {
			ActiveAgreementStatus,
			TerminatedAgreementStatus,
		},
		ActiveAgreementStatus: {
			SupersededAgreementStatus,
			SuspendedAgreementStatus,
			ExpiredAgreementStatus,
			TerminatedAgreementStatus,
		},
		SuspendedAgreementStatus: {
			SupersededAgreementStatus,
			ActiveAgreementStatus,
			ExpiredAgreementStatus,
			TerminatedAgreementStatus,
		},
	},
	[]AgreementStatus{
		SupersededAgreementStatus,
		ExpiredAgreementStatus,
		TerminatedAgreementStatus,
	},
)

// IsValid reports whether the status is known by the domain.
func (s AgreementStatus) IsValid() bool { return agreementStatusTransitions.isValid(s) }

// CanTransitionTo reports whether the status may change to next.
func (s AgreementStatus) CanTransitionTo(next AgreementStatus) bool {
	return agreementStatusTransitions.canTransitionTo(s, next)
}

// ValidateTransitionTo returns an error when the status may not change to next.
func (s AgreementStatus) ValidateTransitionTo(next AgreementStatus) error {
	return agreementStatusTransitions.validateTransitionTo(s, next)
}

// IsTerminal reports whether the status is terminal.
func (s AgreementStatus) IsTerminal() bool { return agreementStatusTransitions.isTerminal(s) }

// String returns the wire/database status value.
func (s AgreementStatus) String() string { return string(s) }

// Agreement is a legal agreement between BNPL and one party: a merchant
// cooperation agreement or a business-partner organizational credit guarantee.
//
// It is distinct from a customer purchase Contract. Snapshots freeze the
// accepted party and commercial facts; later Policy changes never mutate them.
type Agreement struct {
	// ID is the internal BNPL primary key.
	ID AgreementID `db:"id" json:"id"`

	// AgreementType is the legal purpose of the agreement.
	AgreementType AgreementType `db:"agreement_type" json:"agreement_type"`

	// TemplateID and TemplateVersion identify the published template body the
	// agreement document was rendered from.
	TemplateID      AgreementTemplateID `db:"template_id" json:"template_id"`
	TemplateVersion int                 `db:"template_version" json:"template_version"`

	// PartyType tells which of the two party FKs is set.
	PartyType AgreementPartyType `db:"party_type" json:"party_type"`

	// MerchantProfileID is set exactly when PartyType is merchant.
	MerchantProfileID *MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id,omitempty"`

	// The Annex binds an exact BNPL acceptance point and an exact Merchant Master version.
	AcceptancePointID  *MerchantAcceptancePointID `db:"acceptance_point_id" json:"acceptance_point_id,omitempty"`
	MasterAgreementID  *AgreementID               `db:"master_agreement_id" json:"master_agreement_id,omitempty"`
	AnnexPlanID        *FinancingPlanID           `db:"annex_plan_id" json:"annex_plan_id,omitempty"`
	AnnexPlanVersionID *FinancingPlanVersionID    `db:"annex_plan_version_id" json:"annex_plan_version_id,omitempty"`

	// OnboardingOrigin identifies the immutable application that initiated the
	// Annex reservation. It is scheduling provenance, not a legal reuse scope.
	OnboardingOriginDraftID       *MerchantOnboardingDraftID `db:"onboarding_origin_draft_id" json:"-"`
	OnboardingOriginDraftRevision *int64                     `db:"onboarding_origin_draft_revision" json:"-"`

	// BusinessPartnerID is set exactly when PartyType is business_partner.
	BusinessPartnerID *BusinessPartnerID `db:"business_partner_id" json:"business_partner_id,omitempty"`

	// Status is the lifecycle state.
	Status AgreementStatus `db:"status" json:"status"`

	// Lineage is part of the issued document and cannot be rewritten.
	ChangeKind    AgreementChangeKind `db:"change_kind" json:"change_kind"`
	PredecessorID *AgreementID        `db:"predecessor_id" json:"predecessor_id,omitempty"`

	// Governance dates represent the actual cutover, not the contractual window.
	GoverningSince *time.Time `db:"governing_since" json:"governing_since,omitempty"`
	SupersededAt   *time.Time `db:"superseded_at" json:"superseded_at,omitempty"`

	// GenerationCommandID identifies a durable rendering reservation.
	GenerationCommandID   *uuid.UUID `db:"generation_command_id" json:"-"`
	GenerationFingerprint string     `db:"generation_fingerprint" json:"-"`

	// PartySnapshot freezes the party facts at signing time.
	PartySnapshot json.RawMessage `db:"party_snapshot" json:"party_snapshot"`

	// TermsSnapshot freezes the commercial/legal terms at signing time.
	TermsSnapshot json.RawMessage `db:"terms_snapshot" json:"terms_snapshot"`

	// GuaranteedLimitMinor is the guarantee ceiling in minor units. It is
	// positive for organizational credit guarantees and zero otherwise.
	GuaranteedLimitMinor uint64 `db:"guaranteed_limit_minor" json:"guaranteed_limit_minor"`

	// GuaranteedLimitCurrency is the currency of GuaranteedLimitMinor.
	GuaranteedLimitCurrency Currency `db:"guaranteed_limit_currency" json:"guaranteed_limit_currency"`

	// DocumentStorageKey locates the rendered document in object storage.
	DocumentStorageKey string `db:"document_storage_key" json:"-"`

	// DocumentSHA256 is the lowercase hex digest of the rendered document; empty
	// until a document exists.
	DocumentSHA256 string `db:"document_sha256" json:"document_sha256"`

	// DocumentContentType is the media type of the rendered document.
	DocumentContentType string `db:"document_content_type" json:"document_content_type"`

	// ValidFrom and ValidTo bound the period the agreement is in force.
	ValidFrom *time.Time `db:"valid_from" json:"valid_from,omitempty"`
	ValidTo   *time.Time `db:"valid_to" json:"valid_to,omitempty"`

	// RequiredAcceptanceCount is the number of distinct signer acceptances
	// needed before the agreement may become active.
	RequiredAcceptanceCount int `db:"required_acceptance_count" json:"required_acceptance_count"`

	// LastDecisionID is the governed decision that last changed this agreement.
	LastDecisionID *DecisionID `db:"last_decision_id" json:"last_decision_id,omitempty"`

	// CreatedBy is the administrator who created the agreement.
	CreatedBy SubjectID `db:"created_by" json:"created_by"`

	// CreatedAt is when the agreement was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the agreement last changed.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// Validate checks the structural invariants of an agreement.
func (a Agreement) Validate() error {
	const op = "model.Agreement.Validate"

	if !a.AgreementType.IsValid() {
		return fmt.Errorf("%s: %w: %q", op, ErrInvalidAgreementType, a.AgreementType)
	}

	if a.TemplateID.IsZero() {
		return fmt.Errorf("%s: %w: template id is required", op, ErrInvalidAgreement)
	}

	if a.TemplateVersion <= 0 {
		return fmt.Errorf("%s: %w: template version must be positive", op, ErrInvalidAgreement)
	}

	err := a.validateParty()
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	if !a.Status.IsValid() {
		return fmt.Errorf("%s: %w: %q", op, ErrInvalidAgreementStatus, a.Status)
	}

	if err := ValidateAgreementChange(a.ChangeKind, a.PredecessorID); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	err = a.validateOnboardingScope()
	if err != nil {
		return err
	}

	err = a.validateGuarantee()
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	if len(a.PartySnapshot) > 0 && !json.Valid(a.PartySnapshot) {
		return fmt.Errorf("%s: %w: party snapshot is not valid JSON", op, ErrInvalidAgreement)
	}

	if len(a.TermsSnapshot) > 0 && !json.Valid(a.TermsSnapshot) {
		return fmt.Errorf("%s: %w: terms snapshot is not valid JSON", op, ErrInvalidAgreement)
	}

	if a.DocumentSHA256 != "" && !agreementSHA256Pattern.MatchString(a.DocumentSHA256) {
		return fmt.Errorf("%s: %w: document sha256 must be 64 lowercase hex characters", op, ErrInvalidAgreement)
	}

	if a.RequiredAcceptanceCount < 1 {
		return fmt.Errorf("%s: %w: required acceptance count must be at least 1", op, ErrInvalidAgreement)
	}

	if a.ValidFrom != nil && a.ValidTo != nil && !a.ValidTo.After(*a.ValidFrom) {
		return fmt.Errorf("%s: %w: valid to must be after valid from", op, ErrInvalidAgreement)
	}

	if a.CreatedBy.IsZero() {
		return fmt.Errorf("%s: %w: created by is required", op, ErrInvalidAgreement)
	}

	return nil
}

func (a Agreement) validateParty() error {
	const op = "model.Agreement.validateParty"

	if !a.PartyType.IsValid() {
		return fmt.Errorf("%s: %w: %q", op, ErrInvalidAgreementPartyType, a.PartyType)
	}

	if a.PartyType != a.AgreementType.PartyType() {
		return fmt.Errorf(
			"%s: %w: %s agreement requires a %s party",
			op,
			ErrInvalidAgreement,
			a.AgreementType,
			a.AgreementType.PartyType(),
		)
	}

	switch a.PartyType {
	case MerchantAgreementPartyType:
		if a.MerchantProfileID == nil || a.MerchantProfileID.IsZero() || a.BusinessPartnerID != nil {
			return fmt.Errorf("%s: %w: merchant agreement requires only a merchant profile id", op, ErrInvalidAgreement)
		}

	case BusinessPartnerAgreementPartyType:
		if a.BusinessPartnerID == nil || a.BusinessPartnerID.IsZero() || a.MerchantProfileID != nil {
			return fmt.Errorf("%s: %w: business partner agreement requires only a business partner id", op, ErrInvalidAgreement)
		}
	}

	return nil
}

func (a Agreement) validateGuarantee() error {
	const op = "model.Agreement.validateGuarantee"

	err := ValidateNonNegativeAmountMinor(a.GuaranteedLimitMinor)
	if err != nil {
		return fmt.Errorf("%s: %w: guaranteed limit: %w", op, ErrInvalidAgreement, err)
	}

	if !a.GuaranteedLimitCurrency.IsValid() {
		return fmt.Errorf("%s: %w: guaranteed limit currency %q", op, ErrInvalidAgreement, a.GuaranteedLimitCurrency)
	}

	isGuarantee := a.AgreementType == OrganizationalCreditGuaranteeAgreementType

	if isGuarantee && a.GuaranteedLimitMinor == 0 {
		return fmt.Errorf("%s: %w: guarantee agreement requires a positive guaranteed limit", op, ErrInvalidAgreement)
	}

	if !isGuarantee && a.GuaranteedLimitMinor != 0 {
		return fmt.Errorf("%s: %w: only guarantee agreements carry a guaranteed limit", op, ErrInvalidAgreement)
	}

	return nil
}

// IsEffectiveAt reports whether the agreement is active and at lies inside its
// validity window (ValidFrom inclusive, ValidTo exclusive).
func (a Agreement) IsEffectiveAt(at time.Time) bool {
	if a.Status != ActiveAgreementStatus || a.SupersededAt != nil ||
		(a.GoverningSince != nil && at.Before(*a.GoverningSince)) {
		return false
	}

	if a.ValidFrom != nil && at.Before(*a.ValidFrom) {
		return false
	}

	if a.ValidTo != nil && !at.Before(*a.ValidTo) {
		return false
	}

	return true
}

// HasRequiredAcceptances reports whether acceptances contains at least
// RequiredAcceptanceCount distinct signers that accepted this agreement's
// current document and template version.
func (a Agreement) HasRequiredAcceptances(acceptances []AgreementAcceptance) bool {
	if a.RequiredAcceptanceCount < 1 || a.DocumentSHA256 == "" {
		return false
	}

	signers := make(map[SubjectID]struct{}, len(acceptances))

	for _, acceptance := range acceptances {
		if acceptance.AgreementID != a.ID ||
			acceptance.DocumentSHA256 != a.DocumentSHA256 ||
			acceptance.TemplateVersion != a.TemplateVersion {
			continue
		}

		signers[acceptance.SignerSubjectID] = struct{}{}
	}

	return len(signers) >= a.RequiredAcceptanceCount
}

// AgreementAcceptance is one authorized signer's acceptance of an agreement
// document. An agreement may require several distinct signers.
type AgreementAcceptance struct {
	// ID is the internal BNPL primary key.
	ID AgreementAcceptanceID `db:"id" json:"id"`

	// AgreementID is the accepted agreement.
	AgreementID AgreementID `db:"agreement_id" json:"agreement_id"`

	// SignerSubjectID is the Identity Service subject that signed.
	SignerSubjectID SubjectID `db:"signer_subject_id" json:"signer_subject_id"`

	// SigningAuthorityID is the approved authority evidence the signer used.
	SigningAuthorityID SigningAuthorityID `db:"signing_authority_id" json:"signing_authority_id"`

	// DocumentSHA256 is the digest of the document the signer accepted.
	DocumentSHA256 string `db:"document_sha256" json:"document_sha256"`

	// TemplateVersion is the template version of the accepted document.
	TemplateVersion int `db:"template_version" json:"template_version"`

	// AcceptedAt is when the signer accepted.
	AcceptedAt time.Time `db:"accepted_at" json:"accepted_at"`

	// Evidence is non-sensitive acceptance evidence (client metadata, etc.).
	Evidence json.RawMessage `db:"evidence" json:"evidence"`
}

// Validate checks the structural invariants of an acceptance.
func (a AgreementAcceptance) Validate() error {
	const op = "model.AgreementAcceptance.Validate"

	if a.AgreementID.IsZero() {
		return fmt.Errorf("%s: %w: agreement id is required", op, ErrInvalidAgreementAcceptance)
	}

	if a.SignerSubjectID.IsZero() {
		return fmt.Errorf("%s: %w: signer subject id is required", op, ErrInvalidAgreementAcceptance)
	}

	if a.SigningAuthorityID.IsZero() {
		return fmt.Errorf("%s: %w: signing authority id is required", op, ErrInvalidAgreementAcceptance)
	}

	if !agreementSHA256Pattern.MatchString(a.DocumentSHA256) {
		return fmt.Errorf("%s: %w: document sha256 must be 64 lowercase hex characters", op, ErrInvalidAgreementAcceptance)
	}

	if a.TemplateVersion <= 0 {
		return fmt.Errorf("%s: %w: template version must be positive", op, ErrInvalidAgreementAcceptance)
	}

	if a.AcceptedAt.IsZero() {
		return fmt.Errorf("%s: %w: accepted at is required", op, ErrInvalidAgreementAcceptance)
	}

	if len(a.Evidence) > 0 && !json.Valid(a.Evidence) {
		return fmt.Errorf("%s: %w: evidence is not valid JSON", op, ErrInvalidAgreementAcceptance)
	}

	return nil
}
