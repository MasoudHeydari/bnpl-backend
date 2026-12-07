package merchantuc

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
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

// GetProfileInput identifies the authenticated external merchant.
//
// ExternalMerchantID is merchant_profiles.external_merchant_id from Merchant Workspace, not
// merchant_profiles.id.
type GetProfileInput struct {
	// ExternalMerchantID is the resolved Merchant identity mapped to merchant_profiles.external_merchant_id.
	ExternalMerchantID model.ExternalMerchantID
}

// GetProfileOutput carries merchant display attributes and BNPL participation settings.
//
// RiskTier is intentionally omitted from this merchant-facing projection.
type GetProfileOutput struct {
	// ExternalMerchantID is the resolved Merchant identity mapped to merchant_profiles.external_merchant_id.
	ExternalMerchantID model.ExternalMerchantID
	// DisplayName is the BNPL-owned Hosted Checkout/OTP projection.
	DisplayName string
	// Status is the current lifecycle status.
	Status model.MerchantStatus
	// FundingModels lists supported funding models.
	FundingModels []model.FundingModel
	// SettlementModels lists supported settlement models.
	SettlementModels []model.SettlementModel
	// Currencies lists supported currencies.
	Currencies []model.Currency
	// MaxAmountMinor is the maximum allowed purchase amount in minor currency units.
	MaxAmountMinor uint64
	// Currency is the currency for MaxAmountMinor.
	Currency model.Currency
	// MaxTenureMonths is the maximum tenure in months.
	MaxTenureMonths uint
	// Jurisdiction is the operating jurisdiction.
	Jurisdiction model.Jurisdiction
	// CreatedAt is when the record was created.
	CreatedAt time.Time
	// UpdatedAt is when the record was last updated.
	UpdatedAt time.Time
}

// ListOutletsInput identifies the authenticated external merchant and pagination mode.
//
// ExternalMerchantID is the Merchant Workspace identity (merchant_profiles.external_merchant_id), not merchant_profiles.id.
//
// Exactly one of Keyset or Offset is consumed according to Mode.
type ListOutletsInput struct {
	// ExternalMerchantID is the resolved Merchant identity mapped to merchant_profiles.external_merchant_id.
	ExternalMerchantID model.ExternalMerchantID
	// OutletScope is the resolved authorization scope for the query.
	OutletScope model.MerchantOutletScope
	// Mode selects the pagination mode.
	Mode PaginationMode
	// Keyset carries keyset pagination parameters or results.
	Keyset pagination.KeysetRequest
	// Offset carries offset pagination parameters or results.
	Offset pagination.OffsetRequest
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

// ListOutletsOutput carries the outlet page and pagination metadata for the selected mode.
//
// Keyset is set when Mode is keyset. Page is set when Mode is page.
type ListOutletsOutput struct {
	// Outlets lists the outlet records.
	Outlets []Outlet
	// Keyset carries keyset pagination parameters or results.
	Keyset *pagination.KeysetMeta
	// Page carries pagination request or response metadata.
	Page *pagination.PageMeta
}

// ListSalesInput identifies the authenticated external merchant and pagination mode.
//
// ExternalMerchantID is the Merchant Workspace identity (merchant_profiles.external_merchant_id), not merchant_profiles.id.
//
// Exactly one of Keyset or Offset is consumed according to Mode.
type ListSalesInput struct {
	// ExternalMerchantID is the resolved Merchant identity mapped to merchant_profiles.external_merchant_id.
	ExternalMerchantID model.ExternalMerchantID
	// OutletScope is the resolved authorization scope for the query.
	OutletScope model.MerchantOutletScope
	// PurchaseChannel optionally filters sales to one trusted channel
	// (for example payment_link). Empty means all channels.
	PurchaseChannel model.PurchaseChannel
	// Mode selects the pagination mode.
	Mode PaginationMode
	// Keyset carries keyset pagination parameters or results.
	Keyset pagination.KeysetRequest
	// Offset carries offset pagination parameters or results.
	Offset pagination.OffsetRequest
}

// Sale is an API-facing active merchant sale (active contract) summary.
type Sale struct {
	// ID uniquely identifies the record.
	ID model.ContractID
	// CustomerID is the internal customer_profiles.id primary key.
	CustomerID model.CustomerID
	// MerchantOutletID identifies the merchant outlet when present.
	MerchantOutletID *model.MerchantOutletID
	// PurchaseChannel is the trusted sales channel frozen on the contract.
	PurchaseChannel model.PurchaseChannel
	// RequestedAmountMinor is the requested amount in minor currency units.
	RequestedAmountMinor uint64
	// RemainingPrincipalAmountMinor is the remaining principal amount in minor currency units.
	RemainingPrincipalAmountMinor uint64
	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency
	// InstallmentCount is the number of installments in the schedule.
	InstallmentCount int
	// Status is the current lifecycle status.
	Status model.ContractStatus
	// ActivatedAt is when the contract or sale became active.
	ActivatedAt *time.Time
	// CreatedAt is when the record was created.
	CreatedAt time.Time
}

// ListSalesOutput carries the sales page and pagination metadata for the selected mode.
//
// Keyset is set when Mode is keyset. Page is set when Mode is page.
type ListSalesOutput struct {
	// Sales lists the sale records.
	Sales []Sale
	// Keyset carries keyset pagination parameters or results.
	Keyset *pagination.KeysetMeta
	// Page carries pagination request or response metadata.
	Page *pagination.PageMeta
}
