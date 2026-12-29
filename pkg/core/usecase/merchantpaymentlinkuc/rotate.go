package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Rotate issues a new public token for a logical payment link and keeps the
// previous version accepted for the grace period.
//
// It refuses while a previous rotation is still inside its grace period. A
// previous version that is past its deadline is marked expired in the same
// transaction. Grace of zero expires the previous version immediately.
//
// Retries with the same Idempotency-Key and the same effective grace replay the
// new token while the delivery window is open and the version is still ACTIVE.
func (uc *UseCase) Rotate(ctx context.Context, input RotateInput) (RotateOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.Rotate"

	if input.ExternalMerchantID.IsZero() {
		return RotateOutput{}, merchantIDRequiredError()
	}

	if input.LinkID.IsZero() {
		return RotateOutput{}, linkIDRequiredError()
	}

	err := validateIdempotencyKey(input.IdempotencyKey)
	if err != nil {
		return RotateOutput{}, err
	}

	grace, err := uc.resolveGrace(input.GracePeriod)
	if err != nil {
		return RotateOutput{}, err
	}

	var managed model.ManagedMerchantPaymentLink
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		linkQ := uc.paymentLink.Conn(conn)
		loaded, loadErr := linkQ.GetManagedByID(ctx, input.LinkID)
		if loadErr != nil {
			return mapLinkNotFound(fmt.Errorf("%s: load link attribution: %w", op, loadErr))
		}

		managed = loaded
		return authorizeManagedLink(input.ExternalMerchantID, input.OutletScope, managed)
	})
	if err != nil {
		return RotateOutput{}, err
	}

	if managed.IsPublishedPoint() {
		return uc.rotatePublishedPointLink(ctx, input, managed, grace)
	}

	var output RotateOutput

	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					linkQ := uc.paymentLink.Tx(tx)
					current, err := linkQ.GetByID(ctx, input.LinkID)
					if err != nil {
						return mapLinkNotFound(fmt.Errorf("%s: load link attribution: %w", op, err))
					}

					err = authorizeOutlet(input.ExternalMerchantID, input.OutletScope, current)
					if err != nil {
						return err
					}

					// A new version references these parent rows. Take compatible
					// locks before the root to preserve checkout admission order.
					err = linkQ.LockRotationParents(ctx, current)
					if err != nil {
						return fmt.Errorf("%s: lock rotation parents: %w", op, err)
					}

					current, err = lockLinkRoot(ctx, linkQ, current)
					if err != nil {
						return err
					}

					rootID := current.RootLinkID
					fingerprint := rotateFingerprint(input.ExternalMerchantID, rootID, grace)
					storedKey := rotateKeyPrefix + input.IdempotencyKey

					versions, err := linkQ.LockVersionsForRotation(ctx, rootID)
					if err != nil {
						return fmt.Errorf("%s: lock versions: %w", op, err)
					}

					for _, version := range versions {
						err = authorizeChainVersion(current, version)
						if err != nil {
							return err
						}
					}

					now := uc.clock.Now().UTC()
					delivery, err := linkQ.GetIssuanceDeliveryByRootIdempotencyKey(ctx, rootID, storedKey)
					switch {
					case err == nil:
						replayed, replayErr := uc.replayRotate(
							ctx,
							linkQ,
							delivery,
							current,
							fingerprint,
							now,
						)
						if replayErr != nil {
							return replayErr
						}

						output = replayed

						return nil

					case !cerr.IsCode(err, cerr.CodeResourceNotFound):
						return fmt.Errorf("%s: load issuance delivery: %w", op, err)
					}

					rotated, err := uc.rotateVersions(
						ctx,
						linkQ,
						current,
						versions,
						storedKey,
						fingerprint,
						grace,
						now,
					)
					if err != nil {
						return err
					}

					output = rotated

					return nil
				},
			)
		},
	)
	if err != nil {
		return RotateOutput{}, err
	}

	return output, nil
}

func (uc *UseCase) replayRotate(
	ctx context.Context,
	linkQ repo.MerchantPaymentLinkTxQueryer,
	delivery model.MerchantPaymentLinkIssuanceDelivery,
	seed model.MerchantPaymentLink,
	fingerprint string,
	now time.Time,
) (RotateOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.replayRotate"

	if delivery.RequestFingerprint != fingerprint {
		return RotateOutput{}, idempotencyConflictError(
			fmt.Errorf("%s: idempotency key was used for a different request", op),
		)
	}

	if !now.Before(delivery.ExpiresAt) {
		return RotateOutput{}, issuanceReplayUnavailableError(
			fmt.Errorf("%s: delivery expired", op),
		)
	}

	link, err := linkQ.GetByID(ctx, delivery.LinkID)
	if err != nil {
		return RotateOutput{}, fmt.Errorf("%s: load link: %w", op, err)
	}

	err = authorizeChainVersion(seed, link)
	if err != nil {
		return RotateOutput{}, err
	}

	if link.Status != model.ActiveMerchantPaymentLinkStatus || !link.IsAcceptableAt(now) {
		return RotateOutput{}, issuanceReplayUnavailableError(
			fmt.Errorf("%s: link status is %q, not active", op, link.Status),
		)
	}

	_, err = linkQ.MarkIssuanceDeliveryConsumed(ctx, delivery.ID, now)
	if err != nil {
		return RotateOutput{}, fmt.Errorf("%s: mark delivery consumed: %w", op, err)
	}

	var retiring *RetiringLink

	if link.PreviousLinkID != nil {
		previous, err := linkQ.GetByID(ctx, *link.PreviousLinkID)
		if err != nil {
			return RotateOutput{}, fmt.Errorf("%s: load previous version: %w", op, err)
		}

		err = authorizeChainVersion(seed, previous)
		if err != nil {
			return RotateOutput{}, err
		}

		// Preserve the issuance result even if the original grace has since
		// elapsed. Zero grace does not produce a retiring response.
		if previous.ValidUntil != nil && previous.ValidUntil.After(link.ValidFrom) {
			retiring = &RetiringLink{
				LinkID:     previous.ID,
				Version:    previous.Version,
				ValidUntil: *previous.ValidUntil,
			}
		}
	}

	return RotateOutput{
		LinkID:             link.ID,
		RootLinkID:         link.RootLinkID,
		ExternalMerchantID: link.ExternalMerchantID,
		Version:            link.Version,
		Status:             link.Status,
		PublicToken:        link.PublicToken,
		ValidFrom:          link.ValidFrom,
		Retiring:           retiring,
		ExpiresAt:          delivery.ExpiresAt,
		Replayed:           true,
	}, nil
}

func (uc *UseCase) rotateVersions(
	ctx context.Context,
	linkQ repo.MerchantPaymentLinkTxQueryer,
	seed model.MerchantPaymentLink,
	versions []model.MerchantPaymentLink,
	storedKey string,
	fingerprint string,
	grace time.Duration,
	now time.Time,
) (RotateOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.rotateVersions"

	var active *model.MerchantPaymentLink

	for i := range versions {
		version := versions[i]

		switch version.Status {
		case model.RetiringMerchantPaymentLinkStatus:
			if version.ValidUntil != nil && !now.Before(*version.ValidUntil) {
				_, err := linkQ.MarkExpired(ctx, version.ID, now)
				if err != nil {
					return RotateOutput{}, fmt.Errorf("%s: expire stale version: %w", op, err)
				}

				continue
			}

			return RotateOutput{}, rotationInProgressError(
				fmt.Errorf("%s: previous rotation still inside grace", op),
			)

		case model.ActiveMerchantPaymentLinkStatus:
			active = &versions[i]
		}
	}

	if active == nil {
		return RotateOutput{}, noActiveLinkError(
			fmt.Errorf("%s: no active version for root %s", op, seed.RootLinkID),
		)
	}

	token, err := uc.newPublicToken()
	if err != nil {
		return RotateOutput{}, err
	}

	var retiringOut *RetiringLink
	previousID := active.ID

	if grace > 0 {
		validUntil := now.Add(grace)

		retired, err := linkQ.MarkRetiring(ctx, active.ID, validUntil, now)
		if err != nil {
			return RotateOutput{}, fmt.Errorf("%s: mark previous retiring: %w", op, err)
		}

		retiringOut = &RetiringLink{
			LinkID:     retired.ID,
			Version:    retired.Version,
			ValidUntil: validUntil,
		}
	} else {
		_, err := linkQ.MarkRetiring(ctx, active.ID, now, now)
		if err != nil {
			return RotateOutput{}, fmt.Errorf("%s: mark previous retiring before expire: %w", op, err)
		}

		_, err = linkQ.MarkExpired(ctx, active.ID, now)
		if err != nil {
			return RotateOutput{}, fmt.Errorf("%s: expire previous immediately: %w", op, err)
		}
	}

	newID := newLinkID()
	created, err := linkQ.Create(ctx, model.MerchantPaymentLink{
		ID:                 newID,
		MerchantProfileID:  active.MerchantProfileID,
		MerchantOutletID:   active.MerchantOutletID,
		ExternalMerchantID: active.ExternalMerchantID,
		ExternalOutletID:   active.ExternalOutletID,
		PurchaseChannel:    model.PaymentLinkPurchaseChannel,
		PublicToken:        token,
		RootLinkID:         active.RootLinkID,
		PreviousLinkID:     &previousID,
		Version:            active.Version + 1,
		Status:             model.ActiveMerchantPaymentLinkStatus,
		ValidFrom:          now,
		ValidUntil:         nil,
		CreatedAt:          now,
		UpdatedAt:          now,
	})
	if err != nil {
		return RotateOutput{}, fmt.Errorf("%s: create next version: %w", op, err)
	}

	_, err = linkQ.CreateIssuanceDelivery(ctx, model.MerchantPaymentLinkIssuanceDelivery{
		RootLinkID:         created.RootLinkID,
		LinkID:             created.ID,
		ExternalMerchantID: created.ExternalMerchantID,
		IdempotencyKey:     storedKey,
		RequestFingerprint: fingerprint,
		ExpiresAt:          now.Add(uc.cfg.IssuanceDeliveryTTL),
		CreatedAt:          now,
	})
	if err != nil {
		return RotateOutput{}, fmt.Errorf("%s: create issuance delivery: %w", op, err)
	}

	return RotateOutput{
		LinkID:             created.ID,
		RootLinkID:         created.RootLinkID,
		ExternalMerchantID: created.ExternalMerchantID,
		Version:            created.Version,
		Status:             created.Status,
		PublicToken:        created.PublicToken,
		ValidFrom:          created.ValidFrom,
		Retiring:           retiringOut,
		ExpiresAt:          now.Add(uc.cfg.IssuanceDeliveryTTL),
		Replayed:           false,
	}, nil
}

// RotateInput describes rotation of the active version of a logical link.
type RotateInput struct {
	Auth               permission.AuthContext
	ExternalMerchantID model.ExternalMerchantID
	OutletScope        model.MerchantOutletScope
	LinkID             model.MerchantPaymentLinkID
	GracePeriod        *time.Duration
	IdempotencyKey     string
}

// RotateOutput carries the new version and its show-once public token.
type RotateOutput struct {
	LinkID             model.MerchantPaymentLinkID
	RootLinkID         model.MerchantPaymentLinkID
	ExternalMerchantID model.ExternalMerchantID
	PointID            *model.MerchantAcceptancePointID
	ActivationRevision int64
	PointPlan          model.PointActivationPlanSelection
	// PreviewOnly identifies internal-only preparation, not purchase readiness.
	PreviewOnly bool
	Version     int64
	Status      model.MerchantPaymentLinkStatus
	PublicToken string
	ValidFrom   time.Time
	Retiring    *RetiringLink
	ExpiresAt   time.Time
	Replayed    bool
}
