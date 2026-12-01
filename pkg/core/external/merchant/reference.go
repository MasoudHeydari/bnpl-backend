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
	TradeName        string
	CommercialStatus OperationalStatus
	AggregateVersion int64
}

// BnplAccessVersions carries coherent aggregate versions for BNPL admission.
type BnplAccessVersions struct {
	MerchantAggregateVersion      int64
	OutletAggregateVersion        int64
	ParticipationAggregateVersion int64
}

// BnplOutletAccess holds Merchant-owned BNPL admission predicates for an outlet.
// Absent or contradictory values must fail closed — never treat missing as allow.
type BnplOutletAccess struct {
	TerminalSetupAllowed bool
	NewCheckoutAllowed   bool
	Blockers             []string
	Versions             BnplAccessVersions
}

// OutletRef is the Merchant Reference projection for an outlet aggregate.
type OutletRef struct {
	OutletID             model.ExternalOutletID
	MerchantID           model.ExternalMerchantID
	DisplayName          string
	Status               OperationalStatus
	Bnpl                 BnplOutletAccess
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
// is returned. Callers must fail closed on incomplete access predicates.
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
	v := r.Bnpl.Versions
	return r.AggregateVersion > 0 && v.OutletAggregateVersion == r.AggregateVersion &&
		v.MerchantAggregateVersion > 0 && v.ParticipationAggregateVersion >= 0 &&
		(v.ParticipationAggregateVersion > 0 || (!r.Bnpl.NewCheckoutAllowed && !r.Bnpl.TerminalSetupAllowed))
}

// SupportsChannel checks the sales surface from the current Reference.
func (r OutletRef) SupportsChannel(channel model.PurchaseChannel) bool {
	switch channel {
	case model.POSPurchaseChannel:
		return slices.Contains(r.Presences, model.OutletPresencePhysical)
	case model.OnlinePurchaseChannel:
		return slices.Contains(r.Presences, model.OutletPresenceVirtual)
	default:
		return false
	}
}
