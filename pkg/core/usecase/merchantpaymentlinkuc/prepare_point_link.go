package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PreparePointLink records an internal root for a verified point scope.
// It must only be called by trusted point commands after authorization;
// existing Outlet permissions are insufficient. Preparation is not activation
// or permission to purchase, and the token is not returned to the caller.
func (uc *UseCase) PreparePointLink(
	ctx context.Context,
	points repo.MerchantAcceptancePoint,
	scope model.MerchantPointPaymentLinkScope,
	key string,
) (model.MerchantPointPaymentLink, error) {
	const op = "merchantpaymentlinkuc.UseCase.PreparePointLink"

	if scope.MerchantProfileID.IsZero() || scope.ExternalMerchantID.IsZero() || scope.AcceptancePointID.IsZero() {
		return model.MerchantPointPaymentLink{}, linkOwnershipError(fmt.Errorf("%s: exact point owner is required", op))
	}

	err := validateIdempotencyKey(key)
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	var result model.MerchantPointPaymentLink
	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					link, err := uc.preparePointLinkTx(ctx, tx, points, scope, key)
					if err != nil {
						return err
					}

					result = link

					return nil
				},
			)
		},
	)
	if err != nil {
		return model.MerchantPointPaymentLink{}, fmt.Errorf("%s: %w", op, err)
	}

	return result, nil
}

func (uc *UseCase) preparePointLinkTx(
	ctx context.Context,
	tx repo.Tx,
	points repo.MerchantAcceptancePoint,
	scope model.MerchantPointPaymentLinkScope,
	key string,
) (model.MerchantPointPaymentLink, error) {
	point, err := uc.lockPointLinkOwner(ctx, tx, points, scope)
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	if point.ChannelSuspended || point.Status != model.PendingReadinessAcceptancePointStatus {
		return model.MerchantPointPaymentLink{}, paymentLinkCreateNotAllowedError(fmt.Errorf("point is %q", point.Status))
	}

	linksQ := uc.paymentLink.Tx(tx)
	pointLinksQ, ok := linksQ.(repo.MerchantPointPaymentLinkTxQueryer)
	if !ok {
		return model.MerchantPointPaymentLink{}, fmt.Errorf("point payment link storage unavailable")
	}

	// Share merchant-wide create-key uniqueness with outlet issuance. The
	// fingerprint binds the source family and exact point.
	storedKey := createKeyPrefix + key
	fingerprint := fmt.Sprintf("%s|point|%s|%s", fingerprintVersion, scope.MerchantProfileID, scope.AcceptancePointID)
	delivery, err := linksQ.GetIssuanceDeliveryByMerchantIdempotencyKey(ctx, scope.ExternalMerchantID, storedKey)
	if err == nil {
		if delivery.RequestFingerprint != fingerprint {
			return model.MerchantPointPaymentLink{}, idempotencyConflictError(fmt.Errorf("key belongs to a different point request"))
		}

		if !uc.clock.Now().UTC().Before(delivery.ExpiresAt) {
			return model.MerchantPointPaymentLink{}, issuanceReplayUnavailableError(fmt.Errorf("point link preparation receipt expired"))
		}

		link, err := pointLinksQ.LockPointVersion(ctx, scope, delivery.LinkID)
		if err != nil {
			return model.MerchantPointPaymentLink{}, err
		}

		if link.Status != model.ActiveMerchantPaymentLinkStatus {
			return model.MerchantPointPaymentLink{}, issuanceReplayUnavailableError(fmt.Errorf("point link version is no longer active"))
		}

		return link, nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.MerchantPointPaymentLink{}, err
	}

	now := uc.clock.Now().UTC()
	token, err := uc.newPublicToken()
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	link, err := pointLinksQ.CreatePointRoot(
		ctx,
		scope,
		newLinkID(),
		token,
		now,
	)
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	_, err = linksQ.CreateIssuanceDelivery(ctx, model.MerchantPaymentLinkIssuanceDelivery{
		RootLinkID:         link.RootLinkID,
		LinkID:             link.ID,
		ExternalMerchantID: scope.ExternalMerchantID,
		IdempotencyKey:     storedKey,
		RequestFingerprint: fingerprint,
		ExpiresAt:          now.Add(uc.cfg.IssuanceDeliveryTTL),
		CreatedAt:          now,
	})
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	return link, nil
}

// lockPointLinkOwner uses the same merchant fence as point lifecycle changes.
func (uc *UseCase) lockPointLinkOwner(
	ctx context.Context,
	tx repo.Tx,
	points repo.MerchantAcceptancePoint,
	scope model.MerchantPointPaymentLinkScope,
) (model.MerchantAcceptancePoint, error) {
	profilesQ := uc.merchantProfile.Tx(tx)
	profile, err := profilesQ.LockByID(ctx, scope.MerchantProfileID)
	if err != nil {
		return model.MerchantAcceptancePoint{}, err
	}

	if profile.ExternalMerchantID != scope.ExternalMerchantID {
		return model.MerchantAcceptancePoint{}, linkOwnershipError(fmt.Errorf("merchant profile does not match point scope"))
	}

	pointsQ := points.Tx(tx)
	point, err := pointsQ.GetByID(ctx, scope.MerchantProfileID, scope.AcceptancePointID)
	if err != nil {
		return model.MerchantAcceptancePoint{}, err
	}

	if point.ID != scope.AcceptancePointID || point.MerchantProfileID != scope.MerchantProfileID ||
		point.SalesChannel.ExternalMerchantID != scope.ExternalMerchantID {
		return model.MerchantAcceptancePoint{}, linkOwnershipError(fmt.Errorf("point does not match merchant scope"))
	}

	return point, nil
}
