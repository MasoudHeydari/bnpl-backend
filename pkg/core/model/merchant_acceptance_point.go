package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// MerchantAcceptancePointID is BNPL's internal identity for an acceptance point.
type MerchantAcceptancePointID uuid.UUID

func ParseMerchantAcceptancePointID(value string) (MerchantAcceptancePointID, error) {
	const op = "model.ParseMerchantAcceptancePointID"

	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantAcceptancePointID{}, fmt.Errorf("%s: parse acceptance point id: %w", op, err)
	}

	return MerchantAcceptancePointID(id), nil
}

func (id MerchantAcceptancePointID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id MerchantAcceptancePointID) String() string { return id.UUID().String() }

func (id MerchantAcceptancePointID) IsZero() bool { return id.UUID() == uuid.Nil }

func (id MerchantAcceptancePointID) MarshalText() ([]byte, error) { return id.UUID().MarshalText() }

func (id *MerchantAcceptancePointID) UnmarshalText(data []byte) error {
	var value uuid.UUID
	err := value.UnmarshalText(data)
	if err != nil {
		return err
	}

	*id = MerchantAcceptancePointID(value)
	return nil
}

func (id *MerchantAcceptancePointID) Scan(src any) error {
	var value uuid.UUID
	err := value.Scan(src)
	if err != nil {
		return err
	}

	*id = MerchantAcceptancePointID(value)
	return nil
}

func (id MerchantAcceptancePointID) Value() (driver.Value, error) { return id.UUID().Value() }

// ExternalSalesChannelID identifies a Merchant-owned sales channel. The
// internal boundary preserves it without assuming the provider's wire format.
type ExternalSalesChannelID string

func (id ExternalSalesChannelID) String() string { return string(id) }

func (id ExternalSalesChannelID) IsZero() bool { return id == "" }

// SalesChannelKind describes where the merchant sells, not the PurchaseChannel
// the buyer uses in BNPL.
type SalesChannelKind string

const (
	WebsiteSalesChannel     SalesChannelKind = "website"
	SocialMediaSalesChannel SalesChannelKind = "social_media"
)

func (k SalesChannelKind) IsOnline() bool {
	return k == WebsiteSalesChannel || k == SocialMediaSalesChannel
}

// SalesChannelStatus is Merchant-owned and must not change BNPL participation.
type SalesChannelStatus string

const (
	ActiveSalesChannel   SalesChannelStatus = "active"
	InactiveSalesChannel SalesChannelStatus = "inactive"
	RetiredSalesChannel  SalesChannelStatus = "retired"
)

// SalesChannelSnapshot is the minimum trusted Merchant observation needed for
// a binding. ReferenceVersion identifies the source observation; DestinationRevision
// identifies the material destination. Neither is generated from a display name
// or accepted from the browser. These tokens are opaque until contract freeze.
type SalesChannelSnapshot struct {
	ID                  ExternalSalesChannelID
	ExternalMerchantID  ExternalMerchantID
	Kind                SalesChannelKind
	Status              SalesChannelStatus
	ReferenceVersion    string
	DestinationRevision string
	ObservedAt          time.Time
}

var (
	ErrInvalidAcceptancePoint         = errors.New("invalid merchant acceptance point")
	ErrInvalidSalesChannelReference   = errors.New("invalid merchant sales channel reference")
	ErrSalesChannelOwnerMismatch      = errors.New("merchant sales channel owner mismatch")
	ErrSalesChannelNotEligible        = errors.New("merchant sales channel cannot be bound")
	ErrSalesChannelDestinationChanged = errors.New("merchant sales channel destination changed")
)

// ValidateBinding verifies this snapshot may bind the exact Merchant and
// channel. This check is not permission to issue a payment link or originate.
func (s SalesChannelSnapshot) ValidateBinding(owner ExternalMerchantID, channel ExternalSalesChannelID) error {
	if owner.IsZero() || channel.IsZero() || s.ExternalMerchantID.IsZero() || s.ID != channel ||
		s.ReferenceVersion == "" || s.DestinationRevision == "" || s.ObservedAt.IsZero() {
		return ErrInvalidSalesChannelReference
	}

	if s.ExternalMerchantID != owner {
		return ErrSalesChannelOwnerMismatch
	}

	if !s.Kind.IsOnline() || s.Status != ActiveSalesChannel {
		return ErrSalesChannelNotEligible
	}

	return nil
}

// MerchantAcceptancePointStatus is the local participation state.
type MerchantAcceptancePointStatus string

// PendingReadinessAcceptancePointStatus grants no BNPL sales authority.
const PendingReadinessAcceptancePointStatus MerchantAcceptancePointStatus = "pending_readiness"

// MerchantAcceptancePoint binds a BNPL merchant profile to a specific
// Merchant-owned sales channel and material destination. It is not an Outlet.
type MerchantAcceptancePoint struct {
	ID                          MerchantAcceptancePointID
	MerchantProfileID           MerchantProfileID
	SalesChannel                SalesChannelSnapshot
	Status                      MerchantAcceptancePointStatus
	LifecycleRevision           int64
	EverActivated               bool
	ChannelSuspended            bool
	ChannelSuspensionGeneration int64
}

// NewMerchantAcceptancePoint records a validated binding with no sales authority.
func NewMerchantAcceptancePoint(
	id MerchantAcceptancePointID,
	profile MerchantProfile,
	channel ExternalSalesChannelID,
	snapshot SalesChannelSnapshot,
) (MerchantAcceptancePoint, error) {
	if id.IsZero() || profile.ID.IsZero() {
		return MerchantAcceptancePoint{}, ErrInvalidAcceptancePoint
	}

	err := snapshot.ValidateBinding(profile.ExternalMerchantID, channel)
	if err != nil {
		return MerchantAcceptancePoint{}, err
	}

	return MerchantAcceptancePoint{
		ID:                id,
		MerchantProfileID: profile.ID,
		SalesChannel:      snapshot,
		Status:            PendingReadinessAcceptancePointStatus,
	}, nil
}

// ValidateCurrentSalesChannel checks continuity against a current authoritative
// observation. Callers still need local readiness and a transaction fence; this
// function neither proves observation freshness nor changes a historical snapshot.
func (p MerchantAcceptancePoint) ValidateCurrentSalesChannel(current SalesChannelSnapshot) error {
	err := current.ValidateBinding(p.SalesChannel.ExternalMerchantID, p.SalesChannel.ID)
	if err != nil {
		return err
	}

	if current.Kind != p.SalesChannel.Kind || current.DestinationRevision != p.SalesChannel.DestinationRevision {
		return ErrSalesChannelDestinationChanged
	}

	return nil
}
