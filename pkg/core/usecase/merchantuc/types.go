package merchantuc

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PaginationMode selects keyset or page-number pagination for list operations.
type PaginationMode string

// Supported merchant pagination modes.
const (
	// PaginationModeKeyset uses after_id / after_created_at seek pagination.
	PaginationModeKeyset PaginationMode = "keyset"

	// PaginationModePage uses page / limit offset pagination.
	PaginationModePage PaginationMode = "page"
)

// IsValid reports whether mode is a supported pagination mode.
func (m PaginationMode) IsValid() bool {
	return m == PaginationModeKeyset || m == PaginationModePage
}

// Outlet is an API-facing merchant selling-point summary.
// An outlet may have PHYSICAL and/or VIRTUAL presence.
type Outlet struct {
	// ID uniquely identifies the record.
	ID model.MerchantOutletID
	// ExternalOutletID is the Merchant Service outlet identity.
	ExternalOutletID model.ExternalOutletID
	// DisplayName is the Merchant-owned outlet display name projection.
	DisplayName string
	// Presences lists sales-surface capabilities (PHYSICAL and/or VIRTUAL).
	Presences []model.OutletPresence

	// OrderPreparationOnly is a projected Merchant restriction, not a live authorization.
	OrderPreparationOnly bool
	// Status is the current lifecycle status.
	Status model.OutletStatus
	// Jurisdiction is the operating jurisdiction.
	Jurisdiction model.Jurisdiction
	// CreatedAt is when the record was created.
	CreatedAt time.Time
	// UpdatedAt is when the record was last updated.
	UpdatedAt time.Time
}

// Sale is a successful historical sale with the current contract servicing state.
type Sale = model.MerchantSale
