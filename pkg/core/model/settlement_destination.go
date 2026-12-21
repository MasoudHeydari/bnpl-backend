package model

import (
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ExternalSettlementDestinationID identifies a payout destination owned by Financial Core.
type ExternalSettlementDestinationID uuid.UUID

// ParseExternalSettlementDestinationID parses a ExternalSettlementDestinationID from its canonical string form.
func ParseExternalSettlementDestinationID(value string) (ExternalSettlementDestinationID, error) {
	const op = "model.ParseExternalSettlementDestinationID"

	id, err := uuid.Parse(value)
	if err != nil {
		return ExternalSettlementDestinationID{}, fmt.Errorf("%s: %w", op, err)
	}

	return ExternalSettlementDestinationID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id ExternalSettlementDestinationID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical destination identifier.
func (id ExternalSettlementDestinationID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this destination identifier is unset.
func (id ExternalSettlementDestinationID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id ExternalSettlementDestinationID) MarshalText() ([]byte, error) {
	return uuid.UUID(id).MarshalText()
}

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *ExternalSettlementDestinationID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = ExternalSettlementDestinationID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *ExternalSettlementDestinationID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = ExternalSettlementDestinationID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id ExternalSettlementDestinationID) Value() (driver.Value, error) {
	return uuid.UUID(id).Value()
}

// SettlementDestinationReference is an observed Financial Core payout route,
// not a reservation. The provider must revalidate this exact pair on write.
type SettlementDestinationReference struct {
	ID         ExternalSettlementDestinationID
	Version    int64
	ObservedAt time.Time
}

// IsValid reports whether all binding and observation fields are present.
func (r SettlementDestinationReference) IsValid() bool {
	return !r.ID.IsZero() && r.Version > 0 && !r.ObservedAt.IsZero()
}
