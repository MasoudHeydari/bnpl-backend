package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RotatePreparedPointLink replaces the active version without rebinding its
// point. It observes the existing rotation grace rules without issuing a
// public token or granting purchase authority.
func (uc *UseCase) RotatePreparedPointLink(
	ctx context.Context,
	points repo.MerchantAcceptancePoint,
	scope model.MerchantPointPaymentLinkScope,
	rootID model.MerchantPaymentLinkID,
	key string,
	requestedGrace *time.Duration,
) (model.MerchantPointPaymentLink, error) {
	const op = "merchantpaymentlinkuc.UseCase.RotatePreparedPointLink"

	if rootID.IsZero() {
		return model.MerchantPointPaymentLink{}, linkIDRequiredError()
	}

	err := validateIdempotencyKey(key)
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	grace, err := uc.resolveGrace(requestedGrace)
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
					point, err := uc.lockPointLinkOwner(ctx, tx, points, scope)
					if err != nil {
						return err
					}

					if point.ChannelSuspended || point.Status != model.PendingReadinessAcceptancePointStatus {
						return paymentLinkCreateNotAllowedError(fmt.Errorf("point is %q", point.Status))
					}

					result, err = uc.rotatePreparedPointLinkTx(
						ctx,
						tx,
						scope,
						rootID,
						key,
						grace,
					)

					return err
				},
			)
		},
	)
	if err != nil {
		return model.MerchantPointPaymentLink{}, fmt.Errorf("%s: %w", op, err)
	}

	return result, nil
}

func (uc *UseCase) rotatePreparedPointLinkTx(
	ctx context.Context,
	tx repo.Tx,
	scope model.MerchantPointPaymentLinkScope,
	rootID model.MerchantPaymentLinkID,
	key string,
	grace time.Duration,
) (model.MerchantPointPaymentLink, error) {
	linksQ := uc.paymentLink.Tx(tx)
	pointLinksQ, ok := linksQ.(repo.MerchantPointPaymentLinkTxQueryer)
	if !ok {
		return model.MerchantPointPaymentLink{}, fmt.Errorf("point payment link storage unavailable")
	}

	root, err := pointLinksQ.LockPointVersion(ctx, scope, rootID)
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	if root.RootLinkID != rootID || root.Version != 1 {
		return model.MerchantPointPaymentLink{}, linkOwnershipError(fmt.Errorf("exact point link root is required"))
	}

	versions, err := pointLinksQ.LockPointLiveVersions(ctx, scope, rootID)
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	now := uc.clock.Now().UTC()
	storedKey := rotateKeyPrefix + key
	fingerprint := rotateFingerprint(scope.ExternalMerchantID, rootID, grace)
	delivery, err := linksQ.GetIssuanceDeliveryByRootIdempotencyKey(ctx, rootID, storedKey)
	switch {
	case err == nil:
		if delivery.RequestFingerprint != fingerprint {
			return model.MerchantPointPaymentLink{}, idempotencyConflictError(fmt.Errorf("key belongs to a different rotation"))
		}

		if !now.Before(delivery.ExpiresAt) {
			return model.MerchantPointPaymentLink{}, issuanceReplayUnavailableError(fmt.Errorf("point link rotation receipt expired"))
		}

		for _, version := range versions {
			if version.ID == delivery.LinkID && version.Status == model.ActiveMerchantPaymentLinkStatus {
				return version, nil
			}
		}

		return model.MerchantPointPaymentLink{}, issuanceReplayUnavailableError(fmt.Errorf("rotated version is no longer active"))

	case !cerr.IsCode(err, cerr.CodeResourceNotFound):
		return model.MerchantPointPaymentLink{}, err
	}

	return uc.rotatePointVersions(
		ctx,
		linksQ,
		pointLinksQ,
		scope,
		versions,
		storedKey,
		fingerprint,
		grace,
		now,
	)
}

func (uc *UseCase) rotatePointVersions(
	ctx context.Context,
	linksQ repo.MerchantPaymentLinkTxQueryer,
	pointLinksQ repo.MerchantPointPaymentLinkTxQueryer,
	scope model.MerchantPointPaymentLinkScope,
	versions []model.MerchantPointPaymentLink,
	storedKey, fingerprint string,
	grace time.Duration,
	now time.Time,
) (model.MerchantPointPaymentLink, error) {
	var active model.MerchantPointPaymentLink
	for _, version := range versions {
		switch version.Status {
		case model.RetiringMerchantPaymentLinkStatus:
			if version.ValidUntil == nil || now.Before(*version.ValidUntil) {
				return model.MerchantPointPaymentLink{}, rotationInProgressError(fmt.Errorf("point link previous version is inside grace"))
			}

			err := pointLinksQ.TransitionPointVersion(
				ctx,
				scope,
				version.ID,
				model.RetiringMerchantPaymentLinkStatus,
				model.ExpiredMerchantPaymentLinkStatus,
				nil,
				now,
			)
			if err != nil {
				return model.MerchantPointPaymentLink{}, err
			}

		case model.ActiveMerchantPaymentLinkStatus:
			active = version
		}
	}

	if active.ID.IsZero() {
		return model.MerchantPointPaymentLink{}, noActiveLinkError(fmt.Errorf("point root has no active version"))
	}

	token, err := uc.newPublicToken()
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	deadline := now.Add(grace)
	err = pointLinksQ.TransitionPointVersion(
		ctx,
		scope,
		active.ID,
		model.ActiveMerchantPaymentLinkStatus,
		model.RetiringMerchantPaymentLinkStatus,
		&deadline,
		now,
	)
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	if grace == 0 {
		err = pointLinksQ.TransitionPointVersion(
			ctx,
			scope,
			active.ID,
			model.RetiringMerchantPaymentLinkStatus,
			model.ExpiredMerchantPaymentLinkStatus,
			nil,
			now,
		)
		if err != nil {
			return model.MerchantPointPaymentLink{}, err
		}
	}

	created, err := pointLinksQ.InsertPointSuccessor(ctx, scope, active, newLinkID(), token, now)
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	_, err = linksQ.CreateIssuanceDelivery(ctx, model.MerchantPaymentLinkIssuanceDelivery{
		RootLinkID:         created.RootLinkID,
		LinkID:             created.ID,
		ExternalMerchantID: scope.ExternalMerchantID,
		IdempotencyKey:     storedKey,
		RequestFingerprint: fingerprint,
		ExpiresAt:          now.Add(uc.cfg.IssuanceDeliveryTTL),
		CreatedAt:          now,
	})
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	return created, nil
}
