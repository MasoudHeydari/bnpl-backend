package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// BusinessPartnerID is the internal BNPL primary key for a business partner.
type BusinessPartnerID uuid.UUID

// ParseBusinessPartnerID parses a BusinessPartnerID from its canonical string form.
func ParseBusinessPartnerID(value string) (BusinessPartnerID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return BusinessPartnerID{}, fmt.Errorf("parse business partner id: %w", err)
	}

	return BusinessPartnerID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id BusinessPartnerID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical business partner identifier.
func (id BusinessPartnerID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this business partner identifier is unset.
func (id BusinessPartnerID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id BusinessPartnerID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *BusinessPartnerID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = BusinessPartnerID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *BusinessPartnerID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = BusinessPartnerID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id BusinessPartnerID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// ExternalOrganizationID is the Identity Service organization identity
// (business_partners.external_organization_id).
//
// It is never the internal BusinessPartnerID and never an authenticated
// subject id.
type ExternalOrganizationID uuid.UUID

// ParseExternalOrganizationID parses an ExternalOrganizationID from its canonical string form.
func ParseExternalOrganizationID(value string) (ExternalOrganizationID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return ExternalOrganizationID{}, fmt.Errorf("parse external organization id: %w", err)
	}

	return ExternalOrganizationID(id), nil
}

// UUID exposes the underlying UUID for persistence boundaries.
func (id ExternalOrganizationID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical external organization identifier.
func (id ExternalOrganizationID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this external organization identifier is unset.
func (id ExternalOrganizationID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id ExternalOrganizationID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *ExternalOrganizationID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = ExternalOrganizationID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *ExternalOrganizationID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = ExternalOrganizationID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id ExternalOrganizationID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// ErrInvalidBusinessPartnerStatus is returned when a business partner status is unknown.
var ErrInvalidBusinessPartnerStatus = errors.New("invalid business partner status")

// BusinessPartnerStatus identifies the BNPL lifecycle state of a business partner.
type BusinessPartnerStatus string

const (
	// ActiveBusinessPartnerStatus indicates the partner may sponsor
	// organizational credit memberships.
	ActiveBusinessPartnerStatus BusinessPartnerStatus = "active"

	// SuspendedBusinessPartnerStatus indicates the partner is temporarily
	// blocked from sponsoring new organizational credit.
	SuspendedBusinessPartnerStatus BusinessPartnerStatus = "suspended"

	// TerminatedBusinessPartnerStatus indicates the partner relationship ended.
	TerminatedBusinessPartnerStatus BusinessPartnerStatus = "terminated"
)

// IsValid reports whether the status is known by the domain.
func (s BusinessPartnerStatus) IsValid() bool {
	switch s {
	case ActiveBusinessPartnerStatus,
		SuspendedBusinessPartnerStatus,
		TerminatedBusinessPartnerStatus:
		return true

	default:
		return false
	}
}

// String returns the wire/database status value.
func (s BusinessPartnerStatus) String() string { return string(s) }

// BusinessPartner is a legal-entity organization that sponsors organizational
// credit for its members.
//
// A BusinessPartner is an organization, not a natural person: it carries no
// person or national-code identity. It is intentionally separate from
// MerchantProfile; a legal entity may be both, but the two aggregates have
// independent lifecycles and identities.
type BusinessPartner struct {
	// ID is the internal BNPL primary key.
	ID BusinessPartnerID `db:"id" json:"id"`

	// ExternalOrganizationID is the Identity Service organization identity.
	ExternalOrganizationID ExternalOrganizationID `db:"external_organization_id" json:"external_organization_id"`

	// DisplayName is the BNPL-owned display projection of the organization name.
	DisplayName string `db:"display_name" json:"display_name"`

	// Status is the BNPL lifecycle state.
	Status BusinessPartnerStatus `db:"status" json:"status"`

	// CreatedAt is when the partner row was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the partner row last changed.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}
