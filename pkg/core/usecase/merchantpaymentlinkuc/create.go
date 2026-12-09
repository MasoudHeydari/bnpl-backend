package merchantpaymentlinkuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Create issues a new logical payment link (version 1) bound to a Merchant
// presence. purchase_channel is always payment_link.
//
// Admission runs outside the write transaction. Retries with the same
// Idempotency-Key and fingerprint replay the public token while the delivery
// window is open.
func (uc *UseCase) Create(ctx context.Context, input CreateInput) (CreateOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.Create"

	if input.ExternalMerchantID.IsZero() {
		return CreateOutput{}, merchantIDRequiredError()
	}

	if input.ExternalOutletID.IsZero() {
		return CreateOutput{}, outletIDRequiredError()
	}

	if input.ExternalPresenceID.IsZero() {
		return CreateOutput{}, presenceIDRequiredError()
	}

	if !input.OutletScope.AllowsOutlet(input.ExternalOutletID) {
		return CreateOutput{}, linkOwnershipError(fmt.Errorf("%s: outlet is outside the current merchant workspace", op))
	}

	err := validateIdempotencyKey(input.IdempotencyKey)
	if err != nil {
		return CreateOutput{}, err
	}

	fingerprint := createFingerprint(
		input.ExternalMerchantID,
		input.ExternalOutletID,
		input.ExternalPresenceID,
	)
	storedKey := createKeyPrefix + input.IdempotencyKey

	replayed, found, err := uc.tryCreateReplay(ctx, input, storedKey, fingerprint)
	if err != nil || found {
		return replayed, err
	}

	presenceRef, err := merchant.AdmitPaymentLinkCreate(
		ctx,
		uc.presence,
		input.ExternalMerchantID,
		input.ExternalOutletID,
		input.ExternalPresenceID,
	)
	if err != nil {
		if errors.Is(err, merchant.ErrPaymentLinkCreateNotAllowed) ||
			errors.Is(err, merchant.ErrReferenceNotFound) {
			return CreateOutput{}, paymentLinkCreateNotAllowedError(err)
		}

		return CreateOutput{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: admit payment link create: %w", op, err))
	}

	var output CreateOutput

	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					profileQ := uc.merchantProfile.Tx(tx)
					outletQ := uc.merchantOutlet.Tx(tx)
					presenceQ := uc.merchantPresence.Tx(tx)
					linkQ := uc.paymentLink.Tx(tx)

					profile, err := profileQ.GetByMerchantID(ctx, input.ExternalMerchantID)
					if err != nil {
						if cerr.IsCode(err, cerr.CodeResourceNotFound) {
							return merchantProfileNotFoundError(err)
						}

						return fmt.Errorf("%s: load merchant profile: %w", op, err)
					}

					profile, err = profileQ.LockByID(ctx, profile.ID)
					if err != nil {
						return fmt.Errorf("%s: lock merchant profile: %w", op, err)
					}

					_, err = linkQ.GetIssuanceDeliveryByMerchantIdempotencyKey(
						ctx,
						input.ExternalMerchantID,
						storedKey,
					)
					switch {
					case err == nil:
						// Release the merchant fence before entering the root-only
						// replay path. It checks current scope and lifecycle again.
						return errCreateReplay

					case !cerr.IsCode(err, cerr.CodeResourceNotFound):
						return fmt.Errorf("%s: recheck issuance delivery: %w", op, err)
					}

					if !profile.Status.IsActive() {
						return merchantNotActiveError(
							fmt.Errorf("%s: merchant status is %q", op, profile.Status),
						)
					}

					outlet, err := outletQ.LockByOutletID(ctx, input.ExternalOutletID)
					if err != nil {
						if cerr.IsCode(err, cerr.CodeResourceNotFound) {
							return outletNotFoundError(err)
						}

						return fmt.Errorf("%s: lock outlet: %w", op, err)
					}

					if outlet.ExternalMerchantID != input.ExternalMerchantID {
						return outletOwnershipError(
							fmt.Errorf("%s: outlet does not belong to merchant", op),
						)
					}

					if !outlet.Status.IsActive() {
						return outletNotActiveError(
							fmt.Errorf("%s: outlet status is %q", op, outlet.Status),
						)
					}

					err = merchantadmission.CheckLocalOutlet(profile, outlet)
					if err != nil {
						return paymentLinkCreateNotAllowedError(err)
					}

					presence, err := presenceQ.UpsertProjection(
						ctx,
						model.MerchantPresence{
							MerchantProfileID:  profile.ID,
							MerchantOutletID:   outlet.ID,
							ExternalMerchantID: input.ExternalMerchantID,
							ExternalOutletID:   input.ExternalOutletID,
							ExternalPresenceID: presenceRef.PresenceID,
							Kind:               presenceRef.Kind,
							Status:             model.MerchantPresenceStatus(presenceRef.Status),
							DisplayName:        presenceRef.DisplayName,
							AggregateVersion:   presenceRef.AggregateVersion,
						},
						uc.clock.Now().UTC(),
					)
					if err != nil {
						return fmt.Errorf("%s: upsert presence projection: %w", op, err)
					}

					err = merchantadmission.CheckEffectivePresence(profile, outlet, presence, presenceRef)
					if err != nil {
						if cerr.IsCode(err, cerr.CodeExternalServiceUnavailable) {
							return err
						}

						return paymentLinkCreateNotAllowedError(err)
					}

					now := uc.clock.Now().UTC()

					token, err := uc.newPublicToken()
					if err != nil {
						return err
					}

					linkID := newLinkID()
					link := model.MerchantPaymentLink{
						ID:                 linkID,
						MerchantProfileID:  profile.ID,
						MerchantOutletID:   outlet.ID,
						MerchantPresenceID: presence.ID,
						ExternalMerchantID: input.ExternalMerchantID,
						ExternalOutletID:   input.ExternalOutletID,
						ExternalPresenceID: presence.ExternalPresenceID,
						PurchaseChannel:    model.PaymentLinkPurchaseChannel,
						PublicToken:        token,
						RootLinkID:         linkID,
						PreviousLinkID:     nil,
						Version:            1,
						Status:             model.ActiveMerchantPaymentLinkStatus,
						ValidFrom:          now,
						ValidUntil:         nil,
						CreatedAt:          now,
						UpdatedAt:          now,
					}

					created, err := linkQ.Create(ctx, link)
					if err != nil {
						return fmt.Errorf("%s: create payment link: %w", op, err)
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
						return fmt.Errorf("%s: create issuance delivery: %w", op, err)
					}

					output = CreateOutput{
						LinkID:             created.ID,
						RootLinkID:         created.RootLinkID,
						ExternalMerchantID: created.ExternalMerchantID,
						ExternalOutletID:   created.ExternalOutletID,
						ExternalPresenceID: created.ExternalPresenceID,
						PurchaseChannel:    created.PurchaseChannel,
						Version:            created.Version,
						Status:             created.Status,
						PublicToken:        created.PublicToken,
						ValidFrom:          created.ValidFrom,
						ExpiresAt:          now.Add(uc.cfg.IssuanceDeliveryTTL),
						Replayed:           false,
					}

					return nil
				},
			)
		},
	)
	if errors.Is(err, errCreateReplay) || cerr.IsCode(err, cerr.CodeIdempotencyConflict) {
		replayed, found, replayErr := uc.tryCreateReplay(ctx, input, storedKey, fingerprint)
		if replayErr != nil || found {
			return replayed, replayErr
		}

		return CreateOutput{}, issuanceReplayUnavailableError(err)
	}

	if err != nil {
		return CreateOutput{}, err
	}

	return output, nil
}

// tryCreateReplay runs separately from admission and fresh issuance so a
// delivered token is recoverable even when the external reference is unavailable.
func (uc *UseCase) tryCreateReplay(
	ctx context.Context,
	input CreateInput,
	storedKey string,
	fingerprint string,
) (CreateOutput, bool, error) {
	const op = "merchantpaymentlinkuc.UseCase.tryCreateReplay"

	var output CreateOutput
	var found bool
	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					linkQ := uc.paymentLink.Tx(tx)
					delivery, err := linkQ.GetIssuanceDeliveryByMerchantIdempotencyKey(
						ctx,
						input.ExternalMerchantID,
						storedKey,
					)
					if err != nil {
						if cerr.IsCode(err, cerr.CodeResourceNotFound) {
							return nil
						}

						return fmt.Errorf("%s: load issuance delivery: %w", op, err)
					}

					found = true
					seed, err := linkQ.GetByID(ctx, delivery.LinkID)
					if err != nil {
						return fmt.Errorf("%s: load issued link: %w", op, err)
					}

					err = authorizeOutlet(input.ExternalMerchantID, input.OutletScope, seed)
					if err != nil {
						return err
					}

					link, err := lockLinkRoot(ctx, linkQ, seed)
					if err != nil {
						return err
					}

					if link.RootLinkID != delivery.RootLinkID || link.ExternalMerchantID != delivery.ExternalMerchantID {
						return fmt.Errorf("%s: inconsistent issuance delivery attribution", op)
					}

					output, err = uc.replayCreate(
						ctx,
						linkQ,
						link,
						delivery,
						fingerprint,
						uc.clock.Now().UTC(),
					)

					return err
				},
			)
		},
	)
	if err != nil {
		return CreateOutput{}, found, err
	}

	return output, found, nil
}

func (uc *UseCase) replayCreate(
	ctx context.Context,
	linkQ repo.MerchantPaymentLinkTxQueryer,
	link model.MerchantPaymentLink,
	delivery model.MerchantPaymentLinkIssuanceDelivery,
	fingerprint string,
	now time.Time,
) (CreateOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.replayCreate"

	if delivery.RequestFingerprint != fingerprint {
		return CreateOutput{}, idempotencyConflictError(
			fmt.Errorf("%s: idempotency key was used for a different request", op),
		)
	}

	if !now.Before(delivery.ExpiresAt) {
		return CreateOutput{}, issuanceReplayUnavailableError(
			fmt.Errorf("%s: delivery expired", op),
		)
	}

	if link.Status != model.ActiveMerchantPaymentLinkStatus || !link.IsAcceptableAt(now) {
		return CreateOutput{}, issuanceReplayUnavailableError(
			fmt.Errorf("%s: link status is %q, not active", op, link.Status),
		)
	}

	_, err := linkQ.MarkIssuanceDeliveryConsumed(ctx, delivery.ID, now)
	if err != nil {
		return CreateOutput{}, fmt.Errorf("%s: mark delivery consumed: %w", op, err)
	}

	return CreateOutput{
		LinkID:             link.ID,
		RootLinkID:         link.RootLinkID,
		ExternalMerchantID: link.ExternalMerchantID,
		ExternalOutletID:   link.ExternalOutletID,
		ExternalPresenceID: link.ExternalPresenceID,
		PurchaseChannel:    link.PurchaseChannel,
		Version:            link.Version,
		Status:             link.Status,
		PublicToken:        link.PublicToken,
		ValidFrom:          link.ValidFrom,
		ExpiresAt:          delivery.ExpiresAt,
		Replayed:           true,
	}, nil
}
