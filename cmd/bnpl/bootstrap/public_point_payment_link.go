package bootstrap

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

// resolvePublicPaymentLink routes both kinds of payment link through a single
// rate-limited entry point. The repository excludes unissued/shadow Points.
func (a *App) resolvePublicPaymentLink(
	ctx context.Context,
	input merchantpaymentlinkuc.ResolvePublicInput,
) (merchantpaymentlinkuc.ResolvePublicOutput, error) {
	publications := merchantpaymentlinkrp.New()

	return a.UseCases.MerchantPaymentLink.ResolvePublicIncludingPoint(ctx, input, publications.GetPublishedPointLinkByToken)
}
