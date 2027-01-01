package model

import (
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// MerchantPaymentLinkIssuanceDeliveryID uniquely identifies an issuance
// delivery row used for idempotent Create/Rotate replay.
type MerchantPaymentLinkIssuanceDeliveryID uuid.UUID

// ParseMerchantPaymentLinkIssuanceDeliveryID parses a delivery id from its
// canonical string form.
func ParseMerchantPaymentLinkIssuanceDeliveryID(value string) (MerchantPaymentLinkIssuanceDeliveryID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantPaymentLinkIssuanceDeliveryID{}, fmt.Errorf(
			"parse merchant payment link issuance delivery id: %w",
			err,
		)
	}

	return MerchantPaymentLinkIssuanceDeliveryID(id), nil
}

func (id MerchantPaymentLinkIssuanceDeliveryID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id MerchantPaymentLinkIssuanceDeliveryID) String() string { return uuid.UUID(id).String() }

func (id MerchantPaymentLinkIssuanceDeliveryID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

func (id MerchantPaymentLinkIssuanceDeliveryID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

func (id *MerchantPaymentLinkIssuanceDeliveryID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantPaymentLinkIssuanceDeliveryID(u)

	return nil
}

func (id *MerchantPaymentLinkIssuanceDeliveryID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = MerchantPaymentLinkIssuanceDeliveryID(u)

	return nil
}

func (id MerchantPaymentLinkIssuanceDeliveryID) Value() (driver.Value, error) {
	return uuid.UUID(id).Value()
}

// MerchantPaymentLinkIssuanceDelivery records idempotency for payment-link
// Create/Rotate so retries can replay the issued public token while the
// delivery window is open.
//
// The public token itself lives on merchant_payment_links; this row only
// tracks the caller key, request fingerprint, and replay window. Token
// material must never be logged.
type MerchantPaymentLinkIssuanceDelivery struct {
	ID MerchantPaymentLinkIssuanceDeliveryID `db:"id" json:"id,omitempty"`

	// RootLinkID scopes idempotency to the logical link chain.
	RootLinkID MerchantPaymentLinkID `db:"root_link_id" json:"root_link_id,omitempty"`

	// LinkID is the version created by this issuance.
	LinkID MerchantPaymentLinkID `db:"link_id" json:"link_id,omitempty"`

	// ExternalMerchantID scopes create-root idempotency before a root exists.
	ExternalMerchantID ExternalMerchantID `db:"external_merchant_id" json:"external_merchant_id,omitempty"`

	// IdempotencyKey is the caller-supplied key (namespaced by operation).
	IdempotencyKey string `db:"idempotency_key" json:"-"`

	// RequestFingerprint is the canonical request fingerprint.
	RequestFingerprint string `db:"request_fingerprint" json:"-"`

	// ExpiresAt is when the token may no longer be replayed to an idempotent retry.
	ExpiresAt time.Time `db:"expires_at" json:"expires_at,omitempty"`

	// ConsumedAt is the first time BNPL extracted the token for a response.
	ConsumedAt *time.Time `db:"consumed_at" json:"consumed_at,omitempty"`

	CreatedAt time.Time `db:"created_at" json:"created_at,omitempty"`
}
