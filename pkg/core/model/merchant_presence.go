package model

import (
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ExternalMerchantPresenceID is the Merchant Service presence identity
// (merchant_presences.external_presence_id).
type ExternalMerchantPresenceID uuid.UUID

// ParseExternalMerchantPresenceID parses an ExternalMerchantPresenceID from its
// canonical string form.
func ParseExternalMerchantPresenceID(value string) (ExternalMerchantPresenceID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return ExternalMerchantPresenceID{}, fmt.Errorf("parse external merchant presence id: %w", err)
	}

	return ExternalMerchantPresenceID(id), nil
}

func (id ExternalMerchantPresenceID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id ExternalMerchantPresenceID) String() string { return uuid.UUID(id).String() }

func (id ExternalMerchantPresenceID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

func (id ExternalMerchantPresenceID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

func (id *ExternalMerchantPresenceID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = ExternalMerchantPresenceID(u)

	return nil
}

func (id *ExternalMerchantPresenceID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = ExternalMerchantPresenceID(u)

	return nil
}

func (id ExternalMerchantPresenceID) Value() (driver.Value, error) {
	return uuid.UUID(id).Value()
}

// MerchantPresenceID is the internal BNPL primary key for a projected merchant
// presence.
type MerchantPresenceID uuid.UUID

// ParseMerchantPresenceID parses a MerchantPresenceID from its canonical string form.
func ParseMerchantPresenceID(value string) (MerchantPresenceID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantPresenceID{}, fmt.Errorf("parse merchant presence id: %w", err)
	}

	return MerchantPresenceID(id), nil
}

func (id MerchantPresenceID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id MerchantPresenceID) String() string { return uuid.UUID(id).String() }

func (id MerchantPresenceID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

func (id MerchantPresenceID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

func (id *MerchantPresenceID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantPresenceID(u)

	return nil
}

func (id *MerchantPresenceID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = MerchantPresenceID(u)

	return nil
}

func (id MerchantPresenceID) Value() (driver.Value, error) {
	return uuid.UUID(id).Value()
}

// MerchantPresenceStatus is the Merchant-owned commercial status of a presence
// as last projected into BNPL.
type MerchantPresenceStatus string

const (
	// UnspecifiedMerchantPresenceStatus means no commercial status has been
	// projected yet.
	UnspecifiedMerchantPresenceStatus MerchantPresenceStatus = ""

	// ActiveMerchantPresenceStatus indicates Merchant reports the presence as
	// commercially active.
	ActiveMerchantPresenceStatus MerchantPresenceStatus = "ACTIVE"

	// InactiveMerchantPresenceStatus indicates Merchant reports the presence as
	// commercially inactive.
	InactiveMerchantPresenceStatus MerchantPresenceStatus = "INACTIVE"

	// SuspendedMerchantPresenceStatus indicates Merchant reports the presence as
	// commercially suspended.
	SuspendedMerchantPresenceStatus MerchantPresenceStatus = "SUSPENDED"

	// ClosedMerchantPresenceStatus indicates Merchant reports the presence as
	// closed.
	ClosedMerchantPresenceStatus MerchantPresenceStatus = "CLOSED"
)

// IsValid reports whether the presence status is a known value or unspecified.
func (s MerchantPresenceStatus) IsValid() bool {
	switch s {
	case UnspecifiedMerchantPresenceStatus,
		ActiveMerchantPresenceStatus,
		InactiveMerchantPresenceStatus,
		SuspendedMerchantPresenceStatus,
		ClosedMerchantPresenceStatus:
		return true

	default:
		return false
	}
}

// IsActive reports whether Merchant currently treats the presence as active.
func (s MerchantPresenceStatus) IsActive() bool {
	return s == ActiveMerchantPresenceStatus
}

// MerchantPresence is BNPL's minimal local projection of a Merchant-owned
// presence (sales page / surface identity).
//
// Presence ownership and lifecycle remain in Merchant Service. BNPL stores only
// the facts required to bind payment links and fail closed when attribution to
// merchant/outlet cannot be proven.
type MerchantPresence struct {
	// ID uniquely identifies this projected presence row.
	ID MerchantPresenceID `db:"id" json:"id,omitempty"`

	// MerchantProfileID is the internal FK to merchant_profiles.id.
	MerchantProfileID MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id,omitempty"`

	// MerchantOutletID is the internal FK to merchant_outlets.id.
	MerchantOutletID MerchantOutletID `db:"merchant_outlet_id" json:"merchant_outlet_id,omitempty"`

	// ExternalMerchantID references the parent merchant's Merchant Service identity.
	ExternalMerchantID ExternalMerchantID `db:"external_merchant_id" json:"external_merchant_id,omitempty"`

	// ExternalOutletID references the outlet's Merchant Service identity.
	ExternalOutletID ExternalOutletID `db:"external_outlet_id" json:"external_outlet_id,omitempty"`

	// ExternalPresenceID is the Merchant Service presence identity.
	ExternalPresenceID ExternalMerchantPresenceID `db:"external_presence_id" json:"external_presence_id,omitempty"`

	// Kind is the sales-surface kind (PHYSICAL or VIRTUAL).
	Kind OutletPresence `db:"kind" json:"kind,omitempty"`

	// Status is the Merchant-owned commercial status last projected.
	Status MerchantPresenceStatus `db:"status" json:"status,omitempty"`

	// DisplayName is an optional Merchant-owned label for the presence.
	DisplayName string `db:"display_name" json:"display_name,omitempty"`

	// AggregateVersion is the Merchant aggregate_version last applied.
	// Zero means unset; never apply an older version.
	AggregateVersion int64 `db:"aggregate_version" json:"aggregate_version,omitempty"`

	// CreatedAt is when the projection was first stored.
	CreatedAt time.Time `db:"created_at" json:"created_at,omitempty"`

	// UpdatedAt is when the projection was last modified.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at,omitempty"`
}
