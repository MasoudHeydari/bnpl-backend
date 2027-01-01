package merchantpaymentlinkuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ResolvePublicInput identifies a public payment-link token for display.
type ResolvePublicInput struct {
	PublicToken string

	// TrustedClientKey is required if the gateway client counter is enabled.
	// Callers must derive it via TrustedClientKey
	// (proof-checked); never pass forgeable X-Forwarded-For alone.
	TrustedClientKey string
}

// ResolvePublicOutput is the merchant/outlet display projection for a usable
// public payment link. It never includes customer credit facts or secrets.
type ResolvePublicOutput struct {
	// PreviewOnly describes publication kind, never current purchase availability.
	PreviewOnly         bool
	ExternalMerchantID  model.ExternalMerchantID
	ExternalOutletID    model.ExternalOutletID
	MerchantDisplayName string
	OutletDisplayName   string
	PurchaseChannel     model.PurchaseChannel
	LinkStatus          model.MerchantPaymentLinkStatus
	ValidUntil          *time.Time
}

// ResolvePublic returns public merchant/outlet display info for a usable
// payment-link token (active, or retiring within grace). Revoked/expired tokens
// are reported as not found.
func (uc *UseCase) ResolvePublic(
	ctx context.Context,
	input ResolvePublicInput,
) (ResolvePublicOutput, error) {
	return uc.ResolvePublicIncludingPoint(ctx, input, nil)
}
