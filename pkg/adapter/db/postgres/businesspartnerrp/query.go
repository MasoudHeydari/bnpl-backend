package businesspartnerrp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// businessPartnerColumns is the shared projection used by all queries.
const businessPartnerColumns = `
	id,
	external_organization_id,
	display_name,
	status,
	created_at,
	updated_at
`

// Create inserts a new business partner and returns the persisted row.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	externalOrganizationID model.ExternalOrganizationID,
	displayName string,
	status model.BusinessPartnerStatus,
	createdAt time.Time,
	updatedAt time.Time,
) (model.BusinessPartner, error) {
	const op = "businesspartnerrp.Create"

	if externalOrganizationID.IsZero() {
		return model.BusinessPartner{}, fmt.Errorf("%s: external organization id is required", op)
	}

	if strings.TrimSpace(displayName) == "" {
		return model.BusinessPartner{}, fmt.Errorf("%s: display name is required", op)
	}

	if !status.IsValid() {
		return model.BusinessPartner{}, fmt.Errorf("%s: %w", op, model.ErrInvalidBusinessPartnerStatus)
	}

	err := postgres.RequiredTimes(
		map[string]time.Time{
			"created_at": createdAt,
			"updated_at": updatedAt,
		},
	)
	if err != nil {
		return model.BusinessPartner{}, err
	}

	const query = `
INSERT INTO business_partners (
	external_organization_id,
	display_name,
	status,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, $5)
RETURNING` + businessPartnerColumns

	return postgres.QueryOne[model.BusinessPartner](
		ctx,
		q,
		"create business partner",
		query,
		externalOrganizationID,
		displayName,
		status,
		createdAt,
		updatedAt,
	)
}

// GetByID returns a business partner by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.BusinessPartnerID,
) (model.BusinessPartner, error) {
	const query = `SELECT` + businessPartnerColumns + `FROM business_partners WHERE id = $1`

	return postgres.QueryOne[model.BusinessPartner](
		ctx,
		q,
		"get business partner by id",
		query,
		id,
	)
}

// GetByExternalOrganizationID returns a business partner by Identity organization id.
func GetByExternalOrganizationID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	externalOrganizationID model.ExternalOrganizationID,
) (model.BusinessPartner, error) {
	const query = `SELECT` + businessPartnerColumns + `FROM business_partners WHERE external_organization_id = $1`

	return postgres.QueryOne[model.BusinessPartner](
		ctx,
		q,
		"get business partner by external organization id",
		query,
		externalOrganizationID,
	)
}

// LockByID returns a business partner by id and locks it for update.
func LockByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.BusinessPartnerID,
) (model.BusinessPartner, error) {
	const query = `SELECT` + businessPartnerColumns + `FROM business_partners WHERE id = $1 FOR UPDATE`

	return postgres.QueryOne[model.BusinessPartner](
		ctx,
		q,
		"lock business partner by id",
		query,
		id,
	)
}

// LockByExternalOrganizationID returns a business partner by Identity
// organization id and locks it for update.
func LockByExternalOrganizationID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	externalOrganizationID model.ExternalOrganizationID,
) (model.BusinessPartner, error) {
	const query = `SELECT` + businessPartnerColumns + `FROM business_partners WHERE external_organization_id = $1 FOR UPDATE`

	return postgres.QueryOne[model.BusinessPartner](
		ctx,
		q,
		"lock business partner by external organization id",
		query,
		externalOrganizationID,
	)
}

// UpdateStatus changes the BNPL lifecycle status and returns the updated row.
func UpdateStatus[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.BusinessPartnerID,
	status model.BusinessPartnerStatus,
	updatedAt time.Time,
) (model.BusinessPartner, error) {
	const op = "businesspartnerrp.UpdateStatus"

	if !status.IsValid() {
		return model.BusinessPartner{}, fmt.Errorf("%s: %w", op, model.ErrInvalidBusinessPartnerStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt})
	if err != nil {
		return model.BusinessPartner{}, err
	}

	const query = `
UPDATE business_partners
SET
	status = $2,
	updated_at = $3
WHERE id = $1
RETURNING` + businessPartnerColumns

	return postgres.QueryOne[model.BusinessPartner](
		ctx,
		q,
		"update business partner status",
		query,
		id,
		status,
		updatedAt,
	)
}

// UpdateDisplayName refreshes the display-name projection and returns the
// updated row.
func UpdateDisplayName[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.BusinessPartnerID,
	displayName string,
	updatedAt time.Time,
) (model.BusinessPartner, error) {
	const op = "businesspartnerrp.UpdateDisplayName"

	if strings.TrimSpace(displayName) == "" {
		return model.BusinessPartner{}, fmt.Errorf("%s: display name is required", op)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt})
	if err != nil {
		return model.BusinessPartner{}, err
	}

	const query = `
UPDATE business_partners
SET
	display_name = $2,
	updated_at = $3
WHERE id = $1
RETURNING` + businessPartnerColumns

	return postgres.QueryOne[model.BusinessPartner](
		ctx,
		q,
		"update business partner display name",
		query,
		id,
		displayName,
		updatedAt,
	)
}
