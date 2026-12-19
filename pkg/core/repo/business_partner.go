package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// BusinessPartnerQueryer defines read-only business partner operations.
type BusinessPartnerQueryer interface {
	// GetByID returns the business partner identified by id.
	GetByID(
		ctx context.Context,
		id model.BusinessPartnerID,
	) (model.BusinessPartner, error)

	// GetByExternalOrganizationID returns the business partner for an Identity
	// Service organization.
	GetByExternalOrganizationID(
		ctx context.Context,
		externalOrganizationID model.ExternalOrganizationID,
	) (model.BusinessPartner, error)
}

// BusinessPartnerConnQueryer exposes business partner operations on a connection.
type BusinessPartnerConnQueryer interface {
	// BusinessPartnerQueryer provides shared business partner query operations.
	BusinessPartnerQueryer
}

// BusinessPartnerTxQueryer exposes transaction-scoped business partner operations.
type BusinessPartnerTxQueryer interface {
	// BusinessPartnerQueryer provides shared business partner query operations.
	BusinessPartnerQueryer

	// Create stores a new business partner inside the current transaction.
	// A duplicate external organization id is reported as a conflict.
	Create(
		ctx context.Context,
		externalOrganizationID model.ExternalOrganizationID,
		displayName string,
		status model.BusinessPartnerStatus,
		createdAt time.Time,
		updatedAt time.Time,
	) (model.BusinessPartner, error)

	// LockByID returns the business partner and locks it for state changes.
	LockByID(
		ctx context.Context,
		id model.BusinessPartnerID,
	) (model.BusinessPartner, error)

	// LockByExternalOrganizationID returns the business partner for an
	// Identity Service organization and locks it for state changes.
	LockByExternalOrganizationID(
		ctx context.Context,
		externalOrganizationID model.ExternalOrganizationID,
	) (model.BusinessPartner, error)

	// UpdateStatus changes the BNPL lifecycle status and returns the updated row.
	UpdateStatus(
		ctx context.Context,
		id model.BusinessPartnerID,
		status model.BusinessPartnerStatus,
		updatedAt time.Time,
	) (model.BusinessPartner, error)

	// UpdateDisplayName refreshes the display-name projection and returns the
	// updated row.
	UpdateDisplayName(
		ctx context.Context,
		id model.BusinessPartnerID,
		displayName string,
		updatedAt time.Time,
	) (model.BusinessPartner, error)
}

// BusinessPartner persists BNPL business partner records.
type BusinessPartner interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) BusinessPartnerConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) BusinessPartnerTxQueryer
}
