package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// DecisionID uniquely identifies a Decision.
type DecisionID uuid.UUID

// ParseDecisionID parses a DecisionID from its canonical string form.
func ParseDecisionID(value string) (DecisionID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return DecisionID{}, fmt.Errorf("parse decision id: %w", err)
	}

	return DecisionID(id), nil
}

func (id DecisionID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id DecisionID) String() string { return uuid.UUID(id).String() }

func (id DecisionID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

func (id DecisionID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

func (id *DecisionID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = DecisionID(u)

	return nil
}

func (id *DecisionID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = DecisionID(u)

	return nil
}

func (id DecisionID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

var (
	// ErrInvalidDecisionID is returned when the decision ID is empty.
	ErrInvalidDecisionID = errors.New("invalid decision id")

	// ErrInvalidDecisionTargetID is returned when the decision target ID is empty.
	ErrInvalidDecisionTargetID = errors.New("invalid decision target id")

	// ErrInvalidDecisionType is returned when an unknown decision type is used.
	ErrInvalidDecisionType = errors.New("invalid decision type")

	// ErrInvalidDecisionTargetType is returned when an unknown decision target type is used.
	ErrInvalidDecisionTargetType = errors.New("invalid decision target type")

	// ErrInvalidDecisionOutcome is returned when an unknown decision outcome is used.
	ErrInvalidDecisionOutcome = errors.New("invalid decision outcome")

	// ErrInvalidDecisionActorType is returned when an unknown decision actor type is used.
	ErrInvalidDecisionActorType = errors.New("invalid decision actor type")

	// ErrDecisionActorIDRequired is returned when an admin decision has no actor ID.
	ErrDecisionActorIDRequired = errors.New("decision actor id required for admin decisions")

	// ErrIncompatibleDecisionOutcome is returned when the outcome is not valid for the decision type.
	ErrIncompatibleDecisionOutcome = errors.New("decision outcome is incompatible with decision type")
)

// DecisionType identifies the business meaning of a governed BNPL decision.
//
// A decision type describes what kind of business question was answered.
// It does not describe the target entity. For example, EligibilityDecisionType
// may apply to a customer profile, merchant profile, or merchant branch profile.
type DecisionType string

const (
	// EligibilityDecisionType determines whether a target may participate in
	// BNPL at the profile or configuration level.
	EligibilityDecisionType DecisionType = "eligibility"

	// CreditLimitDecisionType determines or changes the maximum BNPL exposure
	// allowed for a target.
	//
	// The approved amount itself must be stored in a specialized model such as
	// CreditAccount, MerchantCreditLimit, or BranchCreditLimit.
	CreditLimitDecisionType DecisionType = "credit_limit"

	// RestrictionDecisionType applies, changes, or removes a BNPL restriction
	// for a target.
	RestrictionDecisionType DecisionType = "restriction"

	// ContractApprovalDecisionType determines whether a specific BNPL contract
	// may be created or activated.
	ContractApprovalDecisionType DecisionType = "contract_approval"

	// ManualOverrideDecisionType records a governed manual override of a prior
	// decision.
	ManualOverrideDecisionType DecisionType = "manual_override"

	// PolicyGovernanceDecisionType records an approved business policy publication or activation.
	PolicyGovernanceDecisionType DecisionType = "policy_governance"

	// MembershipDecisionType records a business partner membership lifecycle
	// transition that eligibility, restriction, or credit_limit decisions do
	// not express, such as pending_termination and terminated.
	//
	// Termination is recorded as ApprovedDecisionOutcome with stable reason
	// codes describing the cause. Membership accept/reject reuses
	// EligibilityDecisionType, suspend reuses RestrictionDecisionType, and
	// expiry reuses CreditLimitDecisionType.
	MembershipDecisionType DecisionType = "membership"

	// CreditScopeDecisionType records a governed credit scope transfer
	// (personal <-> organizational) for a credit owner. Internal-only.
	CreditScopeDecisionType DecisionType = "credit_scope"
)

// IsValid reports whether the decision type is known by the domain.
func (t DecisionType) IsValid() bool {
	switch t {
	case EligibilityDecisionType,
		CreditLimitDecisionType,
		RestrictionDecisionType,
		ContractApprovalDecisionType,
		ManualOverrideDecisionType, PolicyGovernanceDecisionType,
		MembershipDecisionType,
		CreditScopeDecisionType:
		return true

	default:
		return false
	}
}

// allowsOutcome reports whether the outcome is compatible with the decision type.
func (t DecisionType) allowsOutcome(o DecisionOutcome) bool {
	switch t {
	case EligibilityDecisionType, ContractApprovalDecisionType, PolicyGovernanceDecisionType:
		switch o {
		case ApprovedDecisionOutcome,
			DeniedDecisionOutcome,
			ConditionalDecisionOutcome:
			return true

		default:
			return false
		}

	case MembershipDecisionType, CreditScopeDecisionType:
		switch o {
		case ApprovedDecisionOutcome,
			DeniedDecisionOutcome:
			return true

		default:
			return false
		}

	case CreditLimitDecisionType:
		switch o {

		case LimitSetDecisionOutcome,
			DeniedDecisionOutcome,
			ConditionalDecisionOutcome:
			return true

		default:
			return false
		}

	case RestrictionDecisionType:
		switch o {

		case RestrictedDecisionOutcome,
			UnrestrictedDecisionOutcome:
			return true

		default:
			return false
		}

	case ManualOverrideDecisionType:
		// A governed manual override may produce any valid outcome.
		return o.IsValid()

	default:
		return false
	}
}

// DecisionTargetType identifies the entity type a decision applies to.
type DecisionTargetType string

const (
	// CustomerProfileDecisionTargetType indicates the decision applies to a
	// customer's BNPL profile.
	CustomerProfileDecisionTargetType DecisionTargetType = "customer_profile"

	// MerchantProfileDecisionTargetType indicates the decision applies to a
	// merchant's BNPL profile.
	MerchantProfileDecisionTargetType DecisionTargetType = "merchant_profile"

	// MerchantOutletDecisionTargetType indicates the decision applies to
	// a merchant branch BNPL profile.
	MerchantOutletDecisionTargetType DecisionTargetType = "merchant_outlet"

	// ContractDecisionTargetType indicates the decision applies to a BNPL
	// contract.
	ContractDecisionTargetType DecisionTargetType = "contract"

	// CheckoutKeyDecisionTargetType indicates the decision applies to a checkout
	// identified by the canonical checkout key.
	CheckoutKeyDecisionTargetType      DecisionTargetType = "checkout_key"
	PolicyVersionDecisionTargetType    DecisionTargetType = "policy_version"
	PolicyAssignmentDecisionTargetType DecisionTargetType = "policy_assignment"

	// BusinessPartnerDecisionTargetType indicates the decision applies to a
	// business partner (BusinessPartnerID).
	BusinessPartnerDecisionTargetType DecisionTargetType = "business_partner"

	// BusinessPartnerMembershipDecisionTargetType indicates the decision
	// applies to a business partner membership (BusinessPartnerMembershipID).
	BusinessPartnerMembershipDecisionTargetType DecisionTargetType = "business_partner_membership"

	// CreditOwnerDecisionTargetType indicates the decision applies to a credit
	// owner (CreditOwnerID), for example a credit scope transfer.
	CreditOwnerDecisionTargetType DecisionTargetType = "credit_owner"

	// MerchantParticipationRequestDecisionTargetType indicates the decision
	// applies to a merchant participation request
	// (MerchantParticipationRequestID).
	MerchantParticipationRequestDecisionTargetType DecisionTargetType = "merchant_participation_request"

	// Point and application decisions use the existing governed Decision ledger.
	MerchantAcceptancePointDecisionTargetType DecisionTargetType = "merchant_acceptance_point"
	MerchantOnboardingDraftDecisionTargetType DecisionTargetType = "merchant_onboarding_draft"

	// MerchantFinancingEligibilityDecisionTargetType indicates the decision
	// applies to a merchant financing plan eligibility
	// (MerchantFinancingEligibilityID).
	MerchantFinancingEligibilityDecisionTargetType DecisionTargetType = "merchant_financing_eligibility"

	// MerchantPurchaseChannelEligibilityDecisionTargetType indicates the
	// decision applies to a merchant purchase channel eligibility
	// (MerchantPurchaseChannelEligibilityID).
	MerchantPurchaseChannelEligibilityDecisionTargetType DecisionTargetType = "merchant_purchase_channel_eligibility"

	// AgreementDecisionTargetType indicates the decision applies to an
	// agreement (AgreementID): generation, activation, expiry, or termination.
	AgreementDecisionTargetType        DecisionTargetType = "agreement"
	SigningAuthorityDecisionTargetType DecisionTargetType = "signing_authority"
)

// IsValid reports whether the decision target type is known by the domain.
func (t DecisionTargetType) IsValid() bool {
	switch t {
	case CustomerProfileDecisionTargetType,
		MerchantProfileDecisionTargetType,
		MerchantOutletDecisionTargetType,
		ContractDecisionTargetType,
		CheckoutKeyDecisionTargetType, PolicyVersionDecisionTargetType, PolicyAssignmentDecisionTargetType,
		BusinessPartnerDecisionTargetType,
		BusinessPartnerMembershipDecisionTargetType,
		CreditOwnerDecisionTargetType,
		MerchantParticipationRequestDecisionTargetType,
		MerchantAcceptancePointDecisionTargetType, MerchantOnboardingDraftDecisionTargetType,
		MerchantFinancingEligibilityDecisionTargetType,
		MerchantPurchaseChannelEligibilityDecisionTargetType,
		AgreementDecisionTargetType, SigningAuthorityDecisionTargetType:
		return true

	default:
		return false
	}
}

// DecisionOutcome identifies the final result of a governed BNPL decision.
type DecisionOutcome string

const (
	// ApprovedDecisionOutcome indicates the requested decision target was
	// approved.
	ApprovedDecisionOutcome DecisionOutcome = "approved"

	// DeniedDecisionOutcome indicates the requested decision target was denied.
	DeniedDecisionOutcome DecisionOutcome = "denied"

	// ConditionalDecisionOutcome indicates approval depends on explicit
	// conditions or constraints.
	ConditionalDecisionOutcome DecisionOutcome = "conditional"

	// LimitSetDecisionOutcome indicates a credit limit was assigned or updated.
	LimitSetDecisionOutcome DecisionOutcome = "limit_set"

	// RestrictedDecisionOutcome indicates a restriction was applied.
	RestrictedDecisionOutcome DecisionOutcome = "restricted"

	// UnrestrictedDecisionOutcome indicates a restriction was removed.
	UnrestrictedDecisionOutcome DecisionOutcome = "unrestricted"
)

// IsValid reports whether the decision outcome is known by the domain.
func (o DecisionOutcome) IsValid() bool {
	switch o {
	case ApprovedDecisionOutcome,
		DeniedDecisionOutcome,
		ConditionalDecisionOutcome,
		LimitSetDecisionOutcome,
		RestrictedDecisionOutcome,
		UnrestrictedDecisionOutcome:
		return true

	default:
		return false
	}
}

// DecisionActorType identifies who or what produced a decision.
type DecisionActorType string

const (
	// SystemDecisionActorType indicates the decision was produced by automated
	// system policy evaluation.
	SystemDecisionActorType DecisionActorType = "system"

	// AdminDecisionActorType indicates the decision was produced by an
	// authorized administrative operator.
	AdminDecisionActorType DecisionActorType = "admin"

	// MerchantDecisionActorType is the verified merchant actor of a Point
	// voluntary lifecycle decision, never an underwriting authority.
	MerchantDecisionActorType DecisionActorType = "merchant"
)

// IsValid reports whether the decision actor type is known by the domain.
func (a DecisionActorType) IsValid() bool {
	switch a {
	case SystemDecisionActorType,
		AdminDecisionActorType, MerchantDecisionActorType:
		return true

	default:
		return false
	}
}

// Decision represents a governed BNPL decision.
//
// A Decision is an immutable audit artifact that explains why a material
// outcome was approved, denied, restricted, overridden, or assigned.
//
// This model stores the common decision envelope only. Specialized outputs must
// be stored in their own models and reference this record by DecisionID.
//
// Examples:
//   - CreditAccount stores the current customer limit and references the governing DecisionID.
//   - CustomerRestriction stores the applied restriction and references DecisionID.
//   - Contract stores or references the approval decision used for activation.
type Decision struct {
	// ID uniquely identifies this decision.
	ID DecisionID `db:"id" json:"id"`

	// Type identifies the business question answered by this decision.
	Type DecisionType `db:"type" json:"type,omitempty"`

	// TargetType identifies the kind of entity this decision applies to.
	TargetType DecisionTargetType `db:"target_type" json:"target_type,omitempty"`

	// TargetID identifies the specific entity this decision applies to.
	TargetID uuid.UUID `db:"target_id" json:"target_id"`

	// Outcome is the final result of the decision.
	Outcome DecisionOutcome `db:"outcome" json:"outcome,omitempty"`

	// ReasonCodes stores stable, machine-readable explanation codes.
	//
	// These codes must come from a controlled catalog and must not be free-text
	// explanations. User-facing messages should be derived from these codes.
	ReasonCodes []string `db:"reason_codes" json:"reason_codes,omitempty"`

	// PolicyID identifies the policy used to evaluate this decision.
	PolicyID string `db:"policy_id" json:"policy_id,omitempty"`

	// PolicyVersion identifies the exact policy version used to evaluate this
	// decision.
	PolicyVersion string `db:"policy_version" json:"policy_version,omitempty"`

	// Jurisdiction identifies the legal or regulatory scope used for this
	// decision.
	Jurisdiction Jurisdiction `db:"jurisdiction" json:"jurisdiction,omitempty"`

	// ActorType identifies whether the decision was produced by the system or by
	// an authorized admin.
	ActorType DecisionActorType `db:"actor_type" json:"actor_type,omitempty"`

	// ActorID identifies the admin or system actor that produced the decision.
	//
	// It may be nil for automated system decisions when the system actor is
	// represented only by ActorType.
	ActorID *uuid.UUID `db:"actor_id" json:"actor_id,omitempty"`

	// PriorDecisionID references the previous decision when this decision is an
	// override, renewal, or correction.
	//
	// The previous decision must not be mutated. A new decision must be created
	// instead.
	PriorDecisionID *DecisionID `db:"prior_decision_id" json:"prior_decision_id,omitempty"`

	// ReviewableUntil indicates the latest time this decision can be reviewed or
	// challenged, when applicable.
	ReviewableUntil *time.Time `db:"reviewable_until" json:"reviewable_until,omitempty"`

	// ExpiresAt indicates when this decision stops being valid for future use.
	//
	// Expiration does not delete or mutate the decision. It only prevents future
	// reliance on it.
	ExpiresAt *time.Time `db:"expires_at" json:"expires_at,omitempty"`

	// DecidedAt is the authoritative time when the decision was made.
	DecidedAt time.Time `db:"decided_at" json:"decided_at"`

	// CreatedAt is when the decision record was persisted.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// IdempotencyKey identifies a client-supplied idempotency token when present.
	IdempotencyKey string `db:"idempotency_key" json:"idempotency_key,omitempty"`

	// IdempotencyFingerprint stores the material checkout inputs used to produce
	// this decision for idempotency conflict detection.
	IdempotencyFingerprint string `db:"idempotency_fingerprint" json:"idempotency_fingerprint,omitempty"`
}

// Validate verifies that the decision envelope is internally consistent.
func (d *Decision) Validate() error {
	if d.ID.IsZero() {
		return ErrInvalidDecisionID
	}

	if d.TargetID == uuid.Nil {
		return ErrInvalidDecisionTargetID
	}

	if !d.Type.IsValid() {
		return ErrInvalidDecisionType
	}

	if !d.TargetType.IsValid() {
		return ErrInvalidDecisionTargetType
	}

	if !d.Outcome.IsValid() {
		return ErrInvalidDecisionOutcome
	}

	if !d.ActorType.IsValid() {
		return ErrInvalidDecisionActorType
	}

	if d.ActorType == MerchantDecisionActorType &&
		(d.TargetType != MerchantAcceptancePointDecisionTargetType ||
			(d.Type != RestrictionDecisionType && d.Type != MembershipDecisionType)) {
		return ErrInvalidDecisionActorType
	}

	if (d.ActorType == AdminDecisionActorType || d.ActorType == MerchantDecisionActorType) && d.ActorID == nil {
		return ErrDecisionActorIDRequired
	}

	if !d.Type.allowsOutcome(d.Outcome) {
		return ErrIncompatibleDecisionOutcome
	}

	return nil
}
