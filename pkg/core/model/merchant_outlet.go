package model

import (
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ExternalOutletID is the Merchant Service outlet identity
// (merchant_outlets.external_outlet_id).
type ExternalOutletID uuid.UUID

// ParseExternalOutletID parses an ExternalOutletID from its canonical string form.
func ParseExternalOutletID(value string) (ExternalOutletID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return ExternalOutletID{}, fmt.Errorf("parse outlet id: %w", err)
	}

	return ExternalOutletID(id), nil
}

func (id ExternalOutletID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id ExternalOutletID) String() string { return uuid.UUID(id).String() }

func (id ExternalOutletID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

func (id ExternalOutletID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

func (id *ExternalOutletID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = ExternalOutletID(u)

	return nil
}

func (id *ExternalOutletID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = ExternalOutletID(u)

	return nil
}

func (id ExternalOutletID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// MerchantOutletID is the internal BNPL primary key for a merchant outlet.
type MerchantOutletID uuid.UUID

// ParseMerchantOutletID parses a MerchantOutletID from its canonical string form.
func ParseMerchantOutletID(value string) (MerchantOutletID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantOutletID{}, fmt.Errorf("parse merchant outlet id: %w", err)
	}

	return MerchantOutletID(id), nil
}

func (id MerchantOutletID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id MerchantOutletID) String() string { return uuid.UUID(id).String() }

func (id MerchantOutletID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

func (id MerchantOutletID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

func (id *MerchantOutletID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantOutletID(u)

	return nil
}

func (id *MerchantOutletID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = MerchantOutletID(u)

	return nil
}

func (id MerchantOutletID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// ExternalPosGpsID is the external POS/GPS device identity used at checkout.
type ExternalPosGpsID uuid.UUID

// ParseExternalPosGpsID parses an ExternalPosGpsID from its canonical string form.
func ParseExternalPosGpsID(value string) (ExternalPosGpsID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return ExternalPosGpsID{}, fmt.Errorf("parse pos gps id: %w", err)
	}

	return ExternalPosGpsID(id), nil
}

func (id ExternalPosGpsID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id ExternalPosGpsID) String() string { return uuid.UUID(id).String() }

func (id ExternalPosGpsID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

func (id ExternalPosGpsID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

func (id *ExternalPosGpsID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = ExternalPosGpsID(u)

	return nil
}

func (id *ExternalPosGpsID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = ExternalPosGpsID(u)

	return nil
}

func (id ExternalPosGpsID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// OutletPresence identifies a sales-surface capability of a MerchantOutlet.
// An outlet may be physical, virtual, or both; presence is not exclusive.
type OutletPresence string

const (
	// OutletPresencePhysical indicates the outlet can serve physical/in-store sales.
	OutletPresencePhysical OutletPresence = "PHYSICAL"

	// OutletPresenceVirtual indicates the outlet can serve virtual/online sales.
	OutletPresenceVirtual OutletPresence = "VIRTUAL"
)

// IsValid reports whether the outlet presence is supported by the domain.
func (p OutletPresence) IsValid() bool {
	return p == OutletPresencePhysical || p == OutletPresenceVirtual
}

// OutletStatus identifies the lifecycle state of a merchant outlet's BNPL
// participation.
type OutletStatus string

const (
	// PendingReviewOutletStatus indicates the outlet has been added but
	// is awaiting approval for BNPL participation.
	PendingReviewOutletStatus OutletStatus = "pending_review"

	// ActiveOutletStatus indicates the outlet may offer BNPL to
	// customers.
	ActiveOutletStatus OutletStatus = "active"

	// DeactivatedOutletStatus indicates the outlet voluntarily or
	// administratively stopped offering BNPL.
	DeactivatedOutletStatus OutletStatus = "deactivated"

	// SuspendedOutletStatus indicates the outlet is temporarily
	// blocked from BNPL activity, typically pending review.
	SuspendedOutletStatus OutletStatus = "suspended"

	// TerminatedOutletStatus indicates the outlet's BNPL
	// participation has ended.
	TerminatedOutletStatus OutletStatus = "terminated"
)

var outletStatusTransitions = newStatusTransitionTable(
	"merchant outlet status",
	map[OutletStatus][]OutletStatus{
		PendingReviewOutletStatus: {
			ActiveOutletStatus,
			DeactivatedOutletStatus,
			SuspendedOutletStatus,
			TerminatedOutletStatus,
		},
		ActiveOutletStatus: {
			DeactivatedOutletStatus,
			SuspendedOutletStatus,
			TerminatedOutletStatus,
		},
		DeactivatedOutletStatus: {
			ActiveOutletStatus,
			SuspendedOutletStatus,
			TerminatedOutletStatus,
		},
		SuspendedOutletStatus: {
			ActiveOutletStatus,
			DeactivatedOutletStatus,
			TerminatedOutletStatus,
		},
	},
	[]OutletStatus{
		TerminatedOutletStatus,
	},
)

// IsValid reports whether the outlet status is known by the domain.
func (s OutletStatus) IsValid() bool {
	return outletStatusTransitions.isValid(s)
}

// CanTransitionTo reports whether the outlet status may change to next.
func (s OutletStatus) CanTransitionTo(next OutletStatus) bool {
	return outletStatusTransitions.canTransitionTo(s, next)
}

// ValidateTransitionTo returns an error when the outlet status may not change to next.
func (s OutletStatus) ValidateTransitionTo(next OutletStatus) error {
	return outletStatusTransitions.validateTransitionTo(s, next)
}

// IsTerminal reports whether the outlet status is terminal.
func (s OutletStatus) IsTerminal() bool {
	return outletStatusTransitions.isTerminal(s)
}

// IsActive reports whether the outlet may offer BNPL.
func (s OutletStatus) IsActive() bool {
	return s == ActiveOutletStatus
}

// OutletCommercialStatus is the Merchant-owned commercial/operational status of
// an outlet projected from Merchant Reference. It is independent of the
// BNPL-owned OutletStatus and must never be used to derive or overwrite it.
//
// The empty value means no commercial status has been projected yet.
type OutletCommercialStatus string

const (
	// UnspecifiedOutletCommercialStatus means no commercial status has been
	// projected from Merchant Reference yet.
	UnspecifiedOutletCommercialStatus OutletCommercialStatus = ""

	// ActiveOutletCommercialStatus indicates Merchant reports the outlet as
	// commercially active.
	ActiveOutletCommercialStatus OutletCommercialStatus = "ACTIVE"

	// InactiveOutletCommercialStatus indicates Merchant reports the outlet as
	// commercially inactive.
	InactiveOutletCommercialStatus OutletCommercialStatus = "INACTIVE"

	// SuspendedOutletCommercialStatus indicates Merchant reports the outlet as
	// commercially suspended.
	SuspendedOutletCommercialStatus OutletCommercialStatus = "SUSPENDED"

	// ClosedOutletCommercialStatus indicates Merchant reports the outlet as
	// closed.
	ClosedOutletCommercialStatus OutletCommercialStatus = "CLOSED"
)

// IsValid reports whether the commercial status is a known value or unspecified.
func (s OutletCommercialStatus) IsValid() bool {
	switch s {
	case UnspecifiedOutletCommercialStatus,
		ActiveOutletCommercialStatus,
		InactiveOutletCommercialStatus,
		SuspendedOutletCommercialStatus,
		ClosedOutletCommercialStatus:
		return true

	default:
		return false
	}
}

// MerchantOutlet represents a merchant selling point (physical and/or virtual).
//
// Financing configuration is inherited from the parent MerchantProfile; outlets
// do not carry per-outlet financial overrides. OfferPreparationMode remains an
// outlet-scoped operational setting snapshotted onto checkout sessions.
type MerchantOutlet struct {
	// ID uniquely identifies this outlet record.
	ID MerchantOutletID `db:"id" json:"id,omitempty"`

	// MerchantProfileID is the internal FK to merchant_profiles.id.
	MerchantProfileID MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id,omitempty"`

	// ExternalMerchantID references the parent merchant's Merchant Service identity.
	ExternalMerchantID ExternalMerchantID `db:"external_merchant_id" json:"external_merchant_id,omitempty"`

	// ExternalOutletID references the outlet's Merchant Service identity.
	ExternalOutletID ExternalOutletID `db:"external_outlet_id" json:"external_outlet_id,omitempty"`

	// DisplayName is the Merchant-owned outlet display name projection.
	DisplayName string `db:"display_name" json:"display_name,omitempty"`

	// Status is the current lifecycle state of the outlet's BNPL participation.
	Status OutletStatus `db:"status" json:"status,omitempty"`

	// CommercialStatus is the Merchant-owned commercial status last projected
	// from Merchant Reference. It never changes Status.
	CommercialStatus OutletCommercialStatus `db:"commercial_status" json:"commercial_status,omitempty"`

	// Presences lists the sales-surface capabilities of this outlet
	// (PHYSICAL and/or VIRTUAL). At least one presence is required.
	Presences []OutletPresence `db:"presences" json:"presences,omitempty"`

	// OrderPreparationOnly is a Merchant-owned projection, not an admission grant.
	OrderPreparationOnly bool `db:"order_preparation_only" json:"order_preparation_only"`

	// Jurisdiction is the regulatory jurisdiction governing this outlet's
	// BNPL activity.
	Jurisdiction Jurisdiction `db:"jurisdiction" json:"jurisdiction,omitempty"`

	// OfferPreparationMode controls when Partner Create prepares the financing
	// offer for checkouts at this outlet.
	//
	// Trusted provisioning sets this value. Merchants cannot select it through
	// Checkout Create input or terminal credentials. CheckoutSession snapshots
	// the effective mode at create time.
	OfferPreparationMode OfferPreparationMode `db:"offer_preparation_mode" json:"-"`

	// AggregateVersion is the Merchant Reference aggregate_version last applied
	// to this local projection. Zero means unset; never apply an older version.
	AggregateVersion int64 `db:"aggregate_version" json:"aggregate_version,omitempty"`

	// CreatedAt is when the outlet was created.
	CreatedAt time.Time `db:"created_at" json:"created_at,omitempty"`

	// UpdatedAt is when the outlet was last modified.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at,omitempty"`
}

// HasPhysicalPresence reports whether the outlet can serve physical sales.
func (o MerchantOutlet) HasPhysicalPresence() bool {
	for _, p := range o.Presences {
		if p == OutletPresencePhysical {
			return true
		}
	}

	return false
}

// HasVirtualPresence reports whether the outlet can serve virtual/online sales.
func (o MerchantOutlet) HasVirtualPresence() bool {
	for _, p := range o.Presences {
		if p == OutletPresenceVirtual {
			return true
		}
	}

	return false
}

// EffectiveOfferPreparationMode returns the outlet preparation mode, defaulting
// to on_start when unset or invalid.
func (o MerchantOutlet) EffectiveOfferPreparationMode() OfferPreparationMode {
	if o.OfferPreparationMode.IsValid() {
		return o.OfferPreparationMode
	}

	return DefaultOfferPreparationMode
}
