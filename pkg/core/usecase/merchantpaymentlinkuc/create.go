package merchantpaymentlinkuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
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

	err := validateIdempotencyKey(input.IdempotencyKey)
	if err != nil {
		return CreateOutput{}, err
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
			errors.Is(err, merchant.ErrReferenceNotFound) ||
			errors.Is(err, merchant.ErrBlocked) {
			return CreateOutput{}, paymentLinkCreateNotAllowedError(err)
		}

		return CreateOutput{}, fmt.Errorf("%s: admit payment link create: %w", op, err)
	}

	fingerprint := createFingerprint(
		input.ExternalMerchantID,
		input.ExternalOutletID,
		input.ExternalPresenceID,
	)
	storedKey := createKeyPrefix + input.IdempotencyKey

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

					now := uc.clock.Now().UTC()

					delivery, err := linkQ.GetIssuanceDeliveryByMerchantIdempotencyKey(
						ctx,
						input.ExternalMerchantID,
						storedKey,
					)
					switch {
					case err == nil:
						replayed, replayErr := uc.replayCreate(ctx, linkQ, delivery, fingerprint, now)
						if replayErr != nil {
							return replayErr
						}

						output = replayed

						return nil

					case !cerr.IsCode(err, cerr.CodeResourceNotFound):
						return fmt.Errorf("%s: load issuance delivery: %w", op, err)
					}

					profile, err := profileQ.GetByMerchantID(ctx, input.ExternalMerchantID)
					if err != nil {
						if cerr.IsCode(err, cerr.CodeResourceNotFound) {
							return merchantProfileNotFoundError(err)
						}

						return fmt.Errorf("%s: load merchant profile: %w", op, err)
					}

					if !profile.Status.IsActive() {
						return merchantNotActiveError(
							fmt.Errorf("%s: merchant status is %q", op, profile.Status),
						)
					}

					profile, err = profileQ.LockByID(ctx, profile.ID)
					if err != nil {
						return fmt.Errorf("%s: lock merchant profile: %w", op, err)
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
						now,
					)
					if err != nil {
						return fmt.Errorf("%s: upsert presence projection: %w", op, err)
					}

					if presence.ExternalMerchantID != input.ExternalMerchantID ||
						presence.ExternalOutletID != input.ExternalOutletID {
						return paymentLinkCreateNotAllowedError(
							fmt.Errorf("%s: projected presence not attributable to merchant/outlet", op),
						)
					}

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
	if err != nil {
		return CreateOutput{}, err
	}

	return output, nil
}

func (uc *UseCase) replayCreate(
	ctx context.Context,
	linkQ repo.MerchantPaymentLinkTxQueryer,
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

	link, err := linkQ.GetByID(ctx, delivery.LinkID)
	if err != nil {
		return CreateOutput{}, fmt.Errorf("%s: load link: %w", op, err)
	}

	if link.Status != model.ActiveMerchantPaymentLinkStatus {
		return CreateOutput{}, issuanceReplayUnavailableError(
			fmt.Errorf("%s: link status is %q, not active", op, link.Status),
		)
	}

	_, err = linkQ.MarkIssuanceDeliveryConsumed(ctx, delivery.ID, now)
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
