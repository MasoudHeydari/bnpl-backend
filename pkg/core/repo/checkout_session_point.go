package repo

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CheckoutSessionPointTxQueryer is the internal source fence for point offers.
// It does not expose an operational Checkout Session or authorize a purchase.
type CheckoutSessionPointTxQueryer interface {
	// LockPointOfferSource locks the already identified checkout revision,
	// the merchant lifecycle fence and the exact still-usable link version.
	// Callers must supply the verified merchant, customer and point separately
	// from request data and must establish commercial authority independently.
	LockPointOfferSource(context.Context, model.PointCheckoutSource) (model.PointCheckoutSource, error)
}
