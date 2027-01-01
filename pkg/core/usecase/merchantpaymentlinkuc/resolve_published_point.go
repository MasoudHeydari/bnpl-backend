package merchantpaymentlinkuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PublishedPointResolution contains only the scoped publication and safe
// display facts. It is not approval for the buyer or a payment outcome.
type PublishedPointResolution struct {
	Publication         model.PublishedMerchantPointPaymentLink
	MerchantDisplayName string
}

// ResolvePublishedPoint reads an explicitly published Point link. Shadow and
// Outlet rows cannot enter this resolver. Runtime callers must apply the same
// gateway proof as the existing public resolver before supplying the client key.
func (uc *UseCase) ResolvePublishedPoint(
	ctx context.Context,
	input ResolvePublicInput,
	readPublication func(context.Context, repo.Conn, string, time.Time) (model.PublishedMerchantPointPaymentLink, error),
) (PublishedPointResolution, error) {
	const op = "merchantpaymentlinkuc.UseCase.ResolvePublishedPoint"

	if readPublication == nil {
		return PublishedPointResolution{}, cerr.ServiceUnavailable(fmt.Errorf("%s: point publication reader is not configured", op))
	}

	if err := uc.enforceResolveClientRateLimit(ctx, input.TrustedClientKey); err != nil {
		return PublishedPointResolution{}, err
	}

	return uc.resolvePublishedPointAfterClientLimit(ctx, input.PublicToken, readPublication)
}

func (uc *UseCase) resolvePublishedPointAfterClientLimit(
	ctx context.Context,
	publicToken string,
	readPublication func(context.Context, repo.Conn, string, time.Time) (model.PublishedMerchantPointPaymentLink, error),
) (PublishedPointResolution, error) {
	const op = "merchantpaymentlinkuc.UseCase.resolvePublishedPointAfterClientLimit"
	if err := merchantpaymentlink.ValidatePublicTokenFormat(publicToken); err != nil {
		return PublishedPointResolution{}, linkNotFoundError(fmt.Errorf("%s: link token is invalid", op))
	}

	var out PublishedPointResolution
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		published, err := readPublication(ctx, conn, publicToken, uc.clock.Now().UTC())
		if err != nil {
			return err
		}

		scope := published.Scope
		if published.Link.ID.IsZero() || published.ActivationRevision <= 0 ||
			scope.MerchantProfileID.IsZero() || scope.ExternalMerchantID.IsZero() || scope.AcceptancePointID.IsZero() {
			return linkNotUsableError(fmt.Errorf("%s: point publication has invalid attribution", op))
		}

		profileQ := uc.merchantProfile.Conn(conn)
		profile, err := profileQ.GetByID(ctx, scope.MerchantProfileID)
		if err != nil {
			return err
		}

		if profile.ExternalMerchantID != scope.ExternalMerchantID || !profile.Status.IsValid() ||
			profile.Status.IsTerminal() || profile.Status == model.SuspendedMerchantStatus ||
			profile.Status == model.DeactivatedMerchantStatus {
			return linkNotUsableError(fmt.Errorf("%s: point merchant is unavailable", op))
		}

		out = PublishedPointResolution{Publication: published, MerchantDisplayName: profile.DisplayName}
		return nil
	})
	if err != nil {
		if errors.Is(err, model.ErrPointTermsNotCovered) {
			return PublishedPointResolution{}, conflictError("POINT_NO_ELIGIBLE_PLAN", "error.payment_link_not_usable", err)
		}
		return PublishedPointResolution{}, fmt.Errorf("%s: resolve point publication: %w", op, err)
	}

	if err := uc.enforceResolveTokenRateLimit(ctx, publicToken); err != nil {
		return PublishedPointResolution{}, err
	}

	return out, nil
}
