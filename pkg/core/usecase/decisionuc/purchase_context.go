package decisionuc

import (
	"context"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const maxMerchantOrderIDLength = 256

// MaxMerchantOrderIDLength is the maximum accepted length for an optional
// merchant-owned online order identifier.
const MaxMerchantOrderIDLength = maxMerchantOrderIDLength

// PurchaseContext identifies the merchant sales surface used for checkout.
// Exactly one source identifier is populated according to Channel.
type PurchaseContext struct {
	// Channel selects physical POS or virtual outlet resolution.
	Channel model.PurchaseChannel
	// ExternalPosGpsID addresses a physical POS terminal when Channel is pos.
	ExternalPosGpsID model.ExternalPosGpsID
	// ExternalOutletID addresses a virtual/online outlet when Channel is online.
	ExternalOutletID model.ExternalOutletID
	// MerchantOrderID optionally correlates an online BNPL checkout to the merchant's own order.
	MerchantOrderID string

	// pointLinkVersion is internal attribution, never supplied by public callers.
	pointLinkVersion model.MerchantPaymentLinkID
}

// Validate reports whether the purchase context shape is client-safe.
//
// The HTTP adapter calls Validate for fail-fast rejection. Create repeats the
// same invariants because callers are not limited to the HTTP adapter.
func (p PurchaseContext) Validate() error {
	return p.validate()
}

// sourceID returns the single external source UUID selected by Channel.
func (p PurchaseContext) sourceID() uuid.UUID {
	if !p.pointLinkVersion.IsZero() {
		return p.pointLinkVersion.UUID()
	}

	switch p.Channel {
	case model.POSPurchaseChannel:
		return p.ExternalPosGpsID.UUID()

	case model.OnlinePurchaseChannel, model.PaymentLinkPurchaseChannel:
		return p.ExternalOutletID.UUID()

	default:
		return uuid.Nil
	}
}

// merchantOrderIDPointer returns nil when no merchant-owned online order was supplied.
func (p PurchaseContext) merchantOrderIDPointer() *string {
	if p.MerchantOrderID == "" {
		return nil
	}

	value := p.MerchantOrderID

	return &value
}

// validate enforces an explicit, non-ambiguous purchase source. Checkout must
// never infer the channel from the presence or absence of optional fields.
func (p PurchaseContext) validate() error {
	if !p.Channel.IsValid() {
		return purchaseChannelInvalidError()
	}

	switch p.Channel {
	case model.POSPurchaseChannel:
		if p.ExternalPosGpsID.IsZero() {
			return posGpsIDRequiredError()
		}

		if !p.ExternalOutletID.IsZero() {
			return outletIDNotAllowedError()
		}

		if p.MerchantOrderID != "" {
			return merchantOrderIDNotAllowedError()
		}

	case model.OnlinePurchaseChannel, model.PaymentLinkPurchaseChannel:
		if p.ExternalOutletID.IsZero() {
			return outletIDRequiredError()
		}

		if !p.ExternalPosGpsID.IsZero() {
			return posGpsIDNotAllowedError()
		}

		if len(p.MerchantOrderID) > maxMerchantOrderIDLength {
			return merchantOrderIDTooLongError()
		}
	}

	return nil
}

// resolveMerchantOutlet locks and returns the selling point mapped to this
// purchase source. POS mappings resolve PHYSICAL-capable outlets; online
// checkouts resolve by ExternalOutletID.
func (p PurchaseContext) resolveMerchantOutlet(
	ctx context.Context,
	outletQ repo.MerchantOutletTxQueryer,
) (model.MerchantOutlet, error) {
	switch p.Channel {
	case model.POSPurchaseChannel:
		return outletQ.LockByPosGpsID(ctx, p.ExternalPosGpsID)

	case model.OnlinePurchaseChannel, model.PaymentLinkPurchaseChannel:
		return outletQ.LockByOutletID(ctx, p.ExternalOutletID)

	default:
		return model.MerchantOutlet{}, purchaseChannelInvalidError()
	}
}

// peekMerchantOutlet resolves the same selling point as resolveMerchantOutlet
// without taking a lock. It is used only to decide which outlet to admit through
// Merchant Reference before the write transaction; the transaction re-resolves
// under lock and is authoritative.
func (p PurchaseContext) peekMerchantOutlet(
	ctx context.Context,
	outletQ repo.MerchantOutletQueryer,
) (model.MerchantOutlet, error) {
	switch p.Channel {
	case model.POSPurchaseChannel:
		return outletQ.GetByPosGpsID(ctx, p.ExternalPosGpsID)

	case model.OnlinePurchaseChannel, model.PaymentLinkPurchaseChannel:
		return outletQ.GetByOutletID(ctx, p.ExternalOutletID)

	default:
		return model.MerchantOutlet{}, purchaseChannelInvalidError()
	}
}

func purchaseContextFromAllocation(allocation model.CheckoutDecisionAllocation) PurchaseContext {
	context := PurchaseContext{
		Channel: allocation.PurchaseChannel,
	}

	if allocation.MerchantOrderID != nil {
		context.MerchantOrderID = *allocation.MerchantOrderID
	}

	switch allocation.PurchaseChannel {
	case model.POSPurchaseChannel:
		context.ExternalPosGpsID = model.ExternalPosGpsID(allocation.PurchaseSourceID)

	case model.OnlinePurchaseChannel, model.PaymentLinkPurchaseChannel:
		context.ExternalOutletID = model.ExternalOutletID(allocation.PurchaseSourceID)
	}

	return context
}
