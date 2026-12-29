package model

import (
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// MerchantPaymentLinkID uniquely identifies a MerchantPaymentLink version row.
type MerchantPaymentLinkID uuid.UUID

// ParseMerchantPaymentLinkID parses a MerchantPaymentLinkID from its canonical
// string form.
func ParseMerchantPaymentLinkID(value string) (MerchantPaymentLinkID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantPaymentLinkID{}, fmt.Errorf("parse merchant payment link id: %w", err)
	}

	return MerchantPaymentLinkID(id), nil
}

func (id MerchantPaymentLinkID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id MerchantPaymentLinkID) String() string { return uuid.UUID(id).String() }

func (id MerchantPaymentLinkID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

func (id MerchantPaymentLinkID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

func (id *MerchantPaymentLinkID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantPaymentLinkID(u)

	return nil
}

func (id *MerchantPaymentLinkID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = MerchantPaymentLinkID(u)

	return nil
}

func (id MerchantPaymentLinkID) Value() (driver.Value, error) {
	return uuid.UUID(id).Value()
}

// MerchantPaymentLinkStatus identifies the lifecycle state of a payment link
// version.
type MerchantPaymentLinkStatus string

// Known merchant payment link lifecycle statuses.
const (
	// ActiveMerchantPaymentLinkStatus indicates the version is current and
	// accepted for customer checkout.
	ActiveMerchantPaymentLinkStatus MerchantPaymentLinkStatus = "active"

	// RetiringMerchantPaymentLinkStatus indicates the version has been
	// superseded but remains accepted until ValidUntil.
	RetiringMerchantPaymentLinkStatus MerchantPaymentLinkStatus = "retiring"

	// ExpiredMerchantPaymentLinkStatus indicates the version is no longer
	// accepted after its grace/validity window elapsed.
	ExpiredMerchantPaymentLinkStatus MerchantPaymentLinkStatus = "expired"

	// RevokedMerchantPaymentLinkStatus indicates the version was
	// administratively invalidated and is never accepted.
	RevokedMerchantPaymentLinkStatus MerchantPaymentLinkStatus = "revoked"
)

// IsValid reports whether the payment link status is known by the domain.
func (s MerchantPaymentLinkStatus) IsValid() bool {
	switch s {
	case ActiveMerchantPaymentLinkStatus,
		RetiringMerchantPaymentLinkStatus,
		ExpiredMerchantPaymentLinkStatus,
		RevokedMerchantPaymentLinkStatus:
		return true

	default:
		return false
	}
}

// MerchantPaymentLink is a versioned public payment link bound to a merchant
// outlet presence.
//
// Versions of one logical link share RootLinkID. previous_link_id chains
// rotations. Exactly one version per root may be active. Public tokens are
// high-entropy and globally unique; they must never be logged.
type MerchantPaymentLink struct {
	// ID uniquely identifies this link version.
	ID MerchantPaymentLinkID `db:"id" json:"id,omitempty"`

	// MerchantProfileID is the internal FK to merchant_profiles.id.
	MerchantProfileID MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id,omitempty"`

	// MerchantOutletID is the internal FK to merchant_outlets.id.
	MerchantOutletID MerchantOutletID `db:"merchant_outlet_id" json:"merchant_outlet_id,omitempty"`

	// ExternalMerchantID references the owning merchant's Merchant Service identity.
	ExternalMerchantID ExternalMerchantID `db:"external_merchant_id" json:"external_merchant_id,omitempty"`

	// ExternalOutletID references the outlet's Merchant Service identity.
	ExternalOutletID ExternalOutletID `db:"external_outlet_id" json:"external_outlet_id,omitempty"`

	// PurchaseChannel is the trusted checkout channel stamped on sessions
	// created from this link. Always payment_link for this aggregate.
	PurchaseChannel PurchaseChannel `db:"purchase_channel" json:"purchase_channel,omitempty"`

	// PublicToken is the high-entropy opaque token shared with customers.
	// It is returned only from Create/Rotate (and idempotent replay). Never log it.
	PublicToken string `db:"public_token" json:"-"`

	// RootLinkID identifies the logical link chain. For version 1 it equals ID.
	RootLinkID MerchantPaymentLinkID `db:"root_link_id" json:"root_link_id,omitempty"`

	// PreviousLinkID references the superseded version, when this row is a rotation.
	PreviousLinkID *MerchantPaymentLinkID `db:"previous_link_id" json:"previous_link_id,omitempty"`

	// Version is the monotonic version within the logical root chain.
	Version int64 `db:"version" json:"version,omitempty"`

	// Status is the current lifecycle state of this version.
	Status MerchantPaymentLinkStatus `db:"status" json:"status,omitempty"`

	// ValidFrom is when this version became usable.
	ValidFrom time.Time `db:"valid_from" json:"valid_from,omitempty"`

	// ValidUntil is the deadline until which a retiring version remains accepted.
	// Nil for active versions; set when retiring; retained when expired.
	ValidUntil *time.Time `db:"valid_until" json:"valid_until,omitempty"`

	CreatedAt time.Time `db:"created_at" json:"created_at,omitempty"`
	UpdatedAt time.Time `db:"updated_at" json:"updated_at,omitempty"`
}

// ManagedMerchantPaymentLink is the merchant-management projection of one
// Outlet or published Acceptance Point version. Public tokens are omitted.
type ManagedMerchantPaymentLink struct {
	ID                        MerchantPaymentLinkID
	RootLinkID                MerchantPaymentLinkID
	PreviousLinkID            *MerchantPaymentLinkID
	MerchantProfileID         MerchantProfileID
	MerchantOutletID          *MerchantOutletID
	MerchantAcceptancePointID *MerchantAcceptancePointID
	PointActivationRevision   *int64
	PointPlan                 PointActivationPlanSelection
	ExternalMerchantID        ExternalMerchantID
	ExternalOutletID          *ExternalOutletID
	PurchaseChannel           PurchaseChannel
	Version                   int64
	Status                    MerchantPaymentLinkStatus
	ValidFrom                 time.Time
	ValidUntil                *time.Time
	CreatedAt                 time.Time
	UpdatedAt                 time.Time
}

// IsPoint reports whether the version is bound to an Acceptance Point.
func (l ManagedMerchantPaymentLink) IsPoint() bool {
	return l.MerchantAcceptancePointID != nil && !l.MerchantAcceptancePointID.IsZero()
}

// IsPublishedPoint reports whether the version is an explicit published Point link.
func (l ManagedMerchantPaymentLink) IsPublishedPoint() bool {
	return l.IsPoint() && l.PointActivationRevision != nil && *l.PointActivationRevision > 0
}

// IsAcceptableAt reports whether the managed version is within its lifecycle window.
func (l ManagedMerchantPaymentLink) IsAcceptableAt(now time.Time) bool {
	switch l.Status {
	case ActiveMerchantPaymentLinkStatus:
		return true

	case RetiringMerchantPaymentLinkStatus:
		return l.ValidUntil != nil && now.Before(*l.ValidUntil)

	default:
		return false
	}
}

// IsAcceptableAt reports whether the link version may start checkout at now:
// it is active, or retiring and now is before ValidUntil.
func (l MerchantPaymentLink) IsAcceptableAt(now time.Time) bool {
	switch l.Status {
	case ActiveMerchantPaymentLinkStatus:
		return true

	case RetiringMerchantPaymentLinkStatus:
		return l.ValidUntil != nil && now.Before(*l.ValidUntil)

	default:
		return false
	}
}
