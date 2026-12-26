package identityorg

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var (
	// ErrNotFound reports that the Identity Service has no organization with
	// the requested id. Callers must fail closed.
	ErrNotFound = errors.New("identity organization not found")

	// ErrBlocked reports a conclusive contract, authorization, or protocol
	// failure that retrying cannot fix. Callers must fail closed.
	ErrBlocked = errors.New("identity organization integration requires correction")
)

// Status is the Identity Service organization status.
type Status string

const (
	// StatusActive is a usable organization.
	StatusActive Status = "ACTIVE"

	// StatusInactive is an organization that is not currently operating.
	StatusInactive Status = "INACTIVE"

	// StatusSuspended is a temporarily blocked organization.
	StatusSuspended Status = "SUSPENDED"

	// StatusClosed is a permanently closed organization.
	StatusClosed Status = "CLOSED"
)

// IsValid reports whether the status is a known value.
func (s Status) IsValid() bool {
	switch s {
	case StatusActive, StatusInactive, StatusSuspended, StatusClosed:
		return true

	default:
		return false
	}
}

// ParseStatus maps an Identity organization status string.
//
// Unknown values fail closed; callers must not invent missing statuses.
func ParseStatus(raw string) (Status, error) {
	status := Status(raw)
	if !status.IsValid() {
		return "", fmt.Errorf("unknown identity organization status %q", raw)
	}

	return status, nil
}

// OrganizationRef is the Identity Service organization reference.
type OrganizationRef struct {
	LegalName      string
	RegistrationID string

	// ExternalID is the Identity Service organization id.
	ExternalID model.ExternalOrganizationID

	// DisplayName is the organization display name.
	DisplayName string

	// Status is the Identity-owned organization status.
	Status Status

	// AggregateVersion increases on every Identity-side organization change.
	AggregateVersion int64
}

// OrganizationClient reads organization references from the Identity Service.
//
// Implementations return ErrNotFound for an unknown organization and ErrBlocked
// for conclusive contract failures. Transport failures (timeout, unavailable,
// open circuit) are returned as other errors and are retryable.
type OrganizationClient interface {
	// GetOrganization returns the current organization reference.
	GetOrganization(
		ctx context.Context,
		externalOrganizationID model.ExternalOrganizationID,
	) (OrganizationRef, error)
}
