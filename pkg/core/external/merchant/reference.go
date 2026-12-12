package merchant

import (
	"context"
	"slices"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// OperationalStatus is the Merchant-owned commercial/operational status.
type OperationalStatus string

const (
	OperationalStatusUnspecified OperationalStatus = ""
	OperationalStatusInactive    OperationalStatus = "INACTIVE"
	OperationalStatusActive      OperationalStatus = "ACTIVE"
	OperationalStatusSuspended   OperationalStatus = "SUSPENDED"
	OperationalStatusClosed      OperationalStatus = "CLOSED"
)

// IsValid reports whether the status is a known non-unspecified value.
func (s OperationalStatus) IsValid() bool {
	switch s {
	case OperationalStatusInactive, OperationalStatusActive, OperationalStatusSuspended, OperationalStatusClosed:
		return true

	default:
		return false
	}
}

// MerchantRef is the Merchant Reference projection for a merchant aggregate.
type MerchantRef struct {
	MerchantID       model.ExternalMerchantID
	LegalName        string
	RegistrationID   string
	TradeName        string
	CommercialStatus OperationalStatus
	AggregateVersion int64
}

// ReferenceVersions carries the Merchant-owned aggregate versions read together
// with one reference response. Merchant participation versions are not part of
// the contract: BNPL owns participation locally.
//
// MerchantAggregateVersion is zero when the Merchant response did not carry a
// merchant dimension; such evidence still covers the outlet dimension.
type ReferenceVersions struct {
	MerchantAggregateVersion int64
	OutletAggregateVersion   int64
}

// OutletRef is the Merchant Reference projection for an outlet aggregate.
//
// It carries commercial facts only (status, presences, order-preparation-only
// flag and versions). Merchant allow predicates and blockers are ignored:
// BNPL-local gates decide whether credit may originate.
type OutletRef struct {
	OutletID             model.ExternalOutletID
	MerchantID           model.ExternalMerchantID
	DisplayName          string
	Status               OperationalStatus
	Versions             ReferenceVersions
	AggregateVersion     int64
	Presences            []model.OutletPresence
	OrderPreparationOnly bool
}

// ListOutletsResult is one page of outlet references.
type ListOutletsResult struct {
	Outlets       []OutletRef
	NextPageToken string
}

// ReferenceClient reads Merchant-owned reference projections used for
// admission, terminal setup, and lifecycle materialization.
//
// Transport failures are retryable unless ErrBlocked or ErrReferenceNotFound
// is returned. Callers must fail closed on incomplete commercial facts.
type ReferenceClient interface {
	GetMerchant(ctx context.Context, merchantID model.ExternalMerchantID) (MerchantRef, error)
	GetOutlet(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		outletID model.ExternalOutletID,
	) (OutletRef, error)
	ListMerchantOutlets(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		pageSize uint32,
		pageToken string,
	) (ListOutletsResult, error)
}

// ValidVersions checks the coherent version tuple independently of admission.
func (r OutletRef) ValidVersions() bool {
	return r.AggregateVersion > 0 && r.Versions.OutletAggregateVersion == r.AggregateVersion &&
		r.Versions.MerchantAggregateVersion >= 0
}

// SupportsChannel checks the sales surface from the current Reference.
func (r OutletRef) SupportsChannel(channel model.PurchaseChannel) bool {
	switch channel {
	case model.POSPurchaseChannel:
		return slices.Contains(r.Presences, model.OutletPresencePhysical)

	case model.OnlinePurchaseChannel:
		return slices.Contains(r.Presences, model.OutletPresenceVirtual)

	case model.PaymentLinkPurchaseChannel:
		// Payment Link is independent of terminal and storefront distribution.
		return slices.Contains(r.Presences, model.OutletPresencePhysical) ||
			slices.Contains(r.Presences, model.OutletPresenceVirtual)

	default:
		return false
	}
}
