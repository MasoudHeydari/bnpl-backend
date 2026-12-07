package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ResolvePublicInput identifies a public payment-link token for display.
type ResolvePublicInput struct {
	PublicToken string

	// TrustedClientKey is an optional gateway-proven client address used as a
	// secondary rate-limit bucket. Callers must derive it via TrustedClientKey
	// (proof-checked); never pass forgeable X-Forwarded-For alone.
	TrustedClientKey string
}

// ResolvePublicOutput is the merchant/presence display projection for a usable
// public payment link. It never includes customer credit facts or secrets.
type ResolvePublicOutput struct {
	ExternalMerchantID   model.ExternalMerchantID
	ExternalOutletID     model.ExternalOutletID
	ExternalPresenceID   model.ExternalMerchantPresenceID
	MerchantDisplayName  string
	PresenceDisplayName  string
	PresenceKind         model.OutletPresence
	PurchaseChannel      model.PurchaseChannel
	LinkStatus           model.MerchantPaymentLinkStatus
	ValidUntil           *time.Time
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

// ResolvePublic returns public merchant/presence display info for a usable
// payment-link token (active, or retiring within grace). Revoked/expired tokens
// are reported as not found.
func (uc *UseCase) ResolvePublic(
	ctx context.Context,
	input ResolvePublicInput,
) (ResolvePublicOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.ResolvePublic"

	if err := uc.enforceResolvePublicRateLimit(ctx, input.PublicToken, input.TrustedClientKey); err != nil {
		return ResolvePublicOutput{}, err
	}

	link, err := uc.loadUsableLink(ctx, input.PublicToken, op)
	if err != nil {
		return ResolvePublicOutput{}, err
	}

	var output ResolvePublicOutput

	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			merchantQ := uc.merchantProfile.Conn(conn)
			presenceQ := uc.merchantPresence.Conn(conn)

			merchant, err := merchantQ.GetByID(ctx, link.MerchantProfileID)
			if err != nil {
				return fmt.Errorf("%s: load merchant profile: %w", op, err)
			}

			presence, err := presenceQ.GetByID(ctx, link.MerchantPresenceID)
			if err != nil {
				return fmt.Errorf("%s: load merchant presence: %w", op, err)
			}

			output = ResolvePublicOutput{
				ExternalMerchantID:  link.ExternalMerchantID,
				ExternalOutletID:    link.ExternalOutletID,
				ExternalPresenceID:  link.ExternalPresenceID,
				MerchantDisplayName: merchant.DisplayName,
				PresenceDisplayName: presence.DisplayName,
				PresenceKind:        presence.Kind,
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

			now := uc.clock.Now().UTC()
			if !found.IsAcceptableAt(now) {
				return linkNotUsableError(fmt.Errorf(
					"%s: payment link status %q is not usable",
					op,
					found.Status,
				))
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
