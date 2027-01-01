package merchant

import (
	"context"
	"slices"
	"time"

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
	MerchantID           model.ExternalMerchantID
	ContractingSubjectID model.ExternalSubjectID
	ObservedAt           time.Time
	TradeName            string
	CommercialStatus     OperationalStatus
	AggregateVersion     int64
	MerchantType         *model.MerchantType
	BaseRegistration     *model.BaseRegistrationStatus
	HasPhysicalOutlet    *bool
}

// ReferenceVersions carries independent source versions. A consumer may read
// the two observations separately; the tuple does not imply remote atomicity. Merchant participation versions are not part of
// the contract: BNPL owns participation locally.
//
// MerchantAggregateVersion is zero in raw Outlet observations. Admission
// obtains the Merchant dimension independently.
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
	OutletID                   model.ExternalOutletID
	MerchantID                 model.ExternalMerchantID
	DisplayName                string
	Status                     OperationalStatus
	Versions                   ReferenceVersions
	AggregateVersion           int64
	Presences                  []model.OutletPresence
	OrderPreparationOnly       bool
	VirtualPresenceAttestation VirtualPresenceAttestation
	ObservedAt                 time.Time
}

// VirtualPresenceAttestation is a Merchant reviewer attestation, not a BNPL grant.
type VirtualPresenceAttestation string

// Closed set of provider attestations for virtual presence.
const (
	VirtualPresenceNotApplicable VirtualPresenceAttestation = "NOT_APPLICABLE"
	VirtualPresenceNotAttested   VirtualPresenceAttestation = "NOT_ATTESTED"
	VirtualPresenceAttested      VirtualPresenceAttestation = "ATTESTED"
)

// ListOutletsResult is one page of outlet references.
type ListOutletsResult struct {
	Outlets       []OutletRef
	NextPageToken string
	ObservedAt    time.Time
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
