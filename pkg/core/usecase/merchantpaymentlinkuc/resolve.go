package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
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

// LoadUsableByPublicToken returns the payment-link version addressed by token
// when it is active or still within a retiring grace window.
func (uc *UseCase) LoadUsableByPublicToken(
	ctx context.Context,
	publicToken string,
) (model.MerchantPaymentLink, error) {
	const op = "merchantpaymentlinkuc.UseCase.LoadUsableByPublicToken"

	return uc.loadUsableLink(ctx, publicToken, op)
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

// ResolvePublicIncludingPoint resolves either a legacy outlet or explicit
// Point publication using the same single client and token rate limit.
func (uc *UseCase) ResolvePublicIncludingPoint(
	ctx context.Context,
	input ResolvePublicInput,
	readPoint func(context.Context, repo.Conn, string, time.Time) (model.PublishedMerchantPointPaymentLink, error),
) (ResolvePublicOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.ResolvePublicIncludingPoint"

	if err := uc.enforceResolveClientRateLimit(ctx, input.TrustedClientKey); err != nil {
		return ResolvePublicOutput{}, err
	}

	link, err := uc.loadUsableLink(ctx, input.PublicToken, op)
	if err != nil {
		if readPoint == nil || !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return ResolvePublicOutput{}, err
		}

		point, err := uc.resolvePublishedPointAfterClientLimit(ctx, input.PublicToken, readPoint)
		if err != nil {
			return ResolvePublicOutput{}, err
		}

		return ResolvePublicOutput{
			ExternalMerchantID:  point.Publication.Scope.ExternalMerchantID,
			MerchantDisplayName: point.MerchantDisplayName,
			PurchaseChannel:     model.PaymentLinkPurchaseChannel,
			LinkStatus:          point.Publication.Link.Status,
			ValidUntil:          point.Publication.Link.ValidUntil,
		}, nil
	}

	if err := uc.enforceResolveTokenRateLimit(ctx, input.PublicToken); err != nil {
		return ResolvePublicOutput{}, err
	}

	var output ResolvePublicOutput

	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			merchantQ := uc.merchantProfile.Conn(conn)
			outletQ := uc.merchantOutlet.Conn(conn)

			merchant, err := merchantQ.GetByID(ctx, link.MerchantProfileID)
			if err != nil {
				return fmt.Errorf("%s: load merchant profile: %w", op, err)
			}

			outlet, err := outletQ.GetByID(ctx, link.MerchantOutletID)
			if err != nil {
				return fmt.Errorf("%s: load source outlet: %w", op, err)
			}

			if link.ExternalMerchantID != merchant.ExternalMerchantID ||
				link.ExternalOutletID != outlet.ExternalOutletID ||
				!link.IsAcceptableAt(uc.clock.Now().UTC()) {
				return linkNotUsableError(fmt.Errorf("%s: public source attribution or lifecycle is invalid", op))
			}

			if err := merchantadmission.CheckPaymentLinkOutlet(merchant, outlet); err != nil {
				return linkNotUsableError(err)
			}

			linkQ := uc.paymentLink.Conn(conn)
			current, err := linkQ.OutletProjectionCurrent(ctx, merchant, outlet)
			if err != nil {
				return fmt.Errorf("%s: check merchant and outlet reference floors: %w", op, err)
			}

			if !current {
				return linkNotUsableError(repo.ErrStaleMerchantReference)
			}

			output = ResolvePublicOutput{
				ExternalMerchantID:  link.ExternalMerchantID,
				ExternalOutletID:    link.ExternalOutletID,
				MerchantDisplayName: merchant.DisplayName,
				OutletDisplayName:   outlet.DisplayName,
				PurchaseChannel:     link.PurchaseChannel,
				LinkStatus:          link.Status,
				ValidUntil:          link.ValidUntil,
			}

			return nil
		},
	)
	if err != nil {
		return ResolvePublicOutput{}, err
	}

	return output, nil
}

func (uc *UseCase) loadUsableLink(
	ctx context.Context,
	publicToken string,
	op string,
) (model.MerchantPaymentLink, error) {
	link, err := uc.LoadHistoricalByPublicToken(ctx, publicToken)
	if err != nil {
		return model.MerchantPaymentLink{}, err
	}

	if !link.IsAcceptableAt(uc.clock.Now().UTC()) {
		return model.MerchantPaymentLink{}, linkNotUsableError(fmt.Errorf("%s: source payment link is not usable", op))
	}

	return link, nil
}

// LoadHistoricalByPublicToken resolves exact source attribution for an
// authenticated checkout continuation. It does not authorize any purchase.
func (uc *UseCase) LoadHistoricalByPublicToken(
	ctx context.Context,
	publicToken string,
) (model.MerchantPaymentLink, error) {
	const op = "merchantpaymentlinkuc.UseCase.LoadHistoricalByPublicToken"

	if err := merchantpaymentlink.ValidatePublicTokenFormat(publicToken); err != nil {
		return model.MerchantPaymentLink{}, linkNotFoundError(err)
	}

	var link model.MerchantPaymentLink

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			linkQ := uc.paymentLink.Conn(conn)

			found, err := linkQ.GetByPublicToken(ctx, publicToken)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return linkNotFoundError(err)
				}

				return fmt.Errorf("%s: load payment link: %w", op, err)
			}

			if found.PurchaseChannel != model.PaymentLinkPurchaseChannel {
				return linkNotUsableError(fmt.Errorf(
					"%s: unexpected purchase channel %q",
					op,
					found.PurchaseChannel,
				))
			}

			link = found

			return nil
		},
	)
	if err != nil {
		return model.MerchantPaymentLink{}, err
	}

	return link, nil
}
