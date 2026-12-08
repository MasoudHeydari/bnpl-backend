package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ErrOrganizationalScopeWithoutMembership reports a corrupt scope state: an
// organizational scope requires an open membership.
var ErrOrganizationalScopeWithoutMembership = errors.New("organizational credit scope requires an open membership")

// CreditOwnerID is the stable BNPL identifier of a legal person.
// Multiple CustomerProfiles may share this identity; no merchant may supply it.
type CreditOwnerID uuid.UUID

// ParseCreditOwnerID parses the stable internal credit-owner UUID.
func ParseCreditOwnerID(raw string) (CreditOwnerID, error) {
	parsed, err := uuid.Parse(raw)
	if err != nil {
		return CreditOwnerID{}, fmt.Errorf("parse credit owner id: %w", err)
	}

	return CreditOwnerID(parsed), nil
}

// UUID exposes the underlying UUID for persistence boundaries.
func (id CreditOwnerID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical credit owner identifier.
func (id CreditOwnerID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this credit owner identifier is unset.
func (id CreditOwnerID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the credit owner UUID as canonical text.
func (id CreditOwnerID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *CreditOwnerID) UnmarshalText(raw []byte) error {
	var v uuid.UUID
	if err := v.UnmarshalText(raw); err != nil {
		return err
	}

	*id = CreditOwnerID(v)
	return nil
}

// Scan reads this identifier from a database value.
func (id *CreditOwnerID) Scan(src any) error {
	var v uuid.UUID
	if err := v.Scan(src); err != nil {
		return err
	}

	*id = CreditOwnerID(v)
	return nil
}

// Value provides a database driver representation of this identifier.
func (id CreditOwnerID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// CreditOwner represents an Iranian legal person and is never the identity
// used for account-level permissions, installment reads, or repayments.
//
// CreditScope, ScopeGeneration and OpenMembershipID persist
// the single valid credit scope of the owner and the fence to its open
// business partner membership. Neither is exposed on public customer APIs.
type CreditOwner struct {
	ID           CreditOwnerID `db:"id" json:"id"`
	NationalCode string        `db:"national_code" json:"-"`
	CreatedAt    time.Time     `db:"created_at" json:"created_at"`

	// CreditScope is the scope credit currently draws from. Nil means no
	// explicit scope was ever assigned; such an owner draws from personal
	// credit while it has no open membership.
	CreditScope *CreditScope `db:"credit_scope" json:"-"`

	// ScopeGeneration identifies the effective allocation period.
	ScopeGeneration int64 `db:"scope_generation" json:"-"`

	// OpenMembershipID references the owner's open business partner
	// membership, when one exists. It is non-nil while the membership is
	// pending, active, suspended, or pending_termination.
	OpenMembershipID *BusinessPartnerMembershipID `db:"open_membership_id" json:"-"`
}

// CreditOwnerCreditState is the internal credit-scope state of a credit owner
// used by use cases. It is persisted on credit_owners (credit_scope and
// open_membership_id) and is never exposed on the public customer API.
//
// Invariants (also enforced by CHECK constraints): an owner has at most one
// scope, and ActiveScope is organizational only while OpenMembershipID is set.
type CreditOwnerCreditState struct {
	// CreditOwnerID identifies the legal person this state describes.
	CreditOwnerID CreditOwnerID `db:"id"`

	// ActiveScope is the scope credit currently draws from. Nil means the
	// credit owner has no explicit scope assignment yet.
	ActiveScope *CreditScope `db:"credit_scope"`

	// ScopeGeneration is read from the locked owner row for governed writes.
	ScopeGeneration int64 `db:"scope_generation"`

	// OpenMembershipID references the credit owner's open business partner
	// membership, when one exists.
	OpenMembershipID *BusinessPartnerMembershipID `db:"open_membership_id"`

	// OpenMembershipStatus is the lifecycle status of the open membership,
	// joined from business_partner_memberships. It is nil without an open
	// membership. It is read-only context for purchase gating.
	OpenMembershipStatus *BusinessPartnerMembershipStatus `db:"open_membership_status"`
}

// HasOpenMembership reports whether an open membership blocks other
// memberships and scope transfers.
func (s CreditOwnerCreditState) HasOpenMembership() bool {
	return s.OpenMembershipID != nil && !s.OpenMembershipID.IsZero()
}

// IsOrganizational reports whether credit currently draws from an
// organizational scope.
func (s CreditOwnerCreditState) IsOrganizational() bool {
	return s.ActiveScope != nil && *s.ActiveScope == OrganizationalCreditScope
}

// Validate verifies the scope invariants of the state.
func (s CreditOwnerCreditState) Validate() error {
	if s.ActiveScope != nil && !s.ActiveScope.IsValid() {
		return fmt.Errorf("invalid credit scope %q", *s.ActiveScope)
	}

	if s.IsOrganizational() && !s.HasOpenMembership() {
		return ErrOrganizationalScopeWithoutMembership
	}

	return nil
}
