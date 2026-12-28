package checkoutsessionuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetPartnerStatus returns the authoritative merchant inquiry projection for a
// checkout the calling merchant owns.
//
// This is a read-only outcome channel. Browser return parameters are UX only
// and must never be treated as payment confirmation. Unlinked open sessions past
// expires_at are projected as expired without writing state or enqueueing
// lifecycle events; durable expiration remains the responsibility of the
// expiration worker.
func (uc *UseCase) GetPartnerStatus(
	ctx context.Context,
	input GetPartnerStatusInput,
) (GetPartnerStatusOutput, error) {
	const op = "checkoutsessionuc.UseCase.GetPartnerStatus"

	if err := input.CheckoutSessionToken.Validate(); err != nil {
		return GetPartnerStatusOutput{}, checkoutSessionTokenInvalidError(err)
	}

	if input.ExternalMerchantID.IsZero() {
		return GetPartnerStatusOutput{}, merchantIDRequiredError()
	}

	if input.MerchantOutletID.IsZero() {
		return GetPartnerStatusOutput{}, outletIDRequiredError()
	}

	var output GetPartnerStatusOutput

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			merchantProfileQ := uc.merchantProfile.Conn(conn)
			sessionQ := uc.checkoutSession.Conn(conn)

			profile, profileErr := merchantProfileQ.GetByMerchantID(ctx, input.ExternalMerchantID)
			if profileErr != nil {
				return profileErr
			}

			found, findErr := sessionQ.GetByPublicToken(ctx, input.CheckoutSessionToken)
			if findErr != nil {
				if cerr.IsCode(findErr, cerr.CodeResourceNotFound) {
					return checkoutSessionNotFoundError(findErr)
				}

				return findErr
			}

			// Foreign checkouts are reported as missing so a merchant cannot probe
			// for another merchant's or outlet's order references.
			if found.MerchantProfileID != profile.ID || !found.OwnedByOutlet(input.MerchantOutletID) {
				return checkoutSessionNotFoundError(
					fmt.Errorf("%s: checkout session is owned by another merchant or outlet", op),
				)
			}

			status := projectedCheckoutStatus(found, uc.clock.Now().UTC())

			output = GetPartnerStatusOutput{
				CheckoutSessionToken: found.PublicToken,
				MerchantOrderID:      found.MerchantOrderID,
				Status:               status,
				AmountMinor:          found.RequestedAmountMinor,
				Currency:             found.Currency,
			}

			if status == model.VerifyPendingCheckoutSessionStatus {
				output.VerificationDeadlineAt = found.VerificationDeadlineAt
			}

			if status == model.CompletedCheckoutSessionStatus {
				output.CompletedAt = found.CompletedAt
				output.CompletionMethod = found.CompletionMethod
				if found.IsMerchantVerified() {
					output.VerifiedAt = found.MerchantVerifiedAt
					if output.VerifiedAt == nil {
						output.VerifiedAt = found.CompletedAt
					}
				}
			}

			return nil
		},
	)
	if err != nil {
		return GetPartnerStatusOutput{}, err
	}

	return output, nil
}

// GetPartnerStatusInput carries a merchant status poll.
type GetPartnerStatusInput struct {
	// CheckoutSessionToken is the public token of the checkout being polled.
	CheckoutSessionToken model.CheckoutSessionToken

	// ExternalMerchantID is the authenticated merchant identity.
	ExternalMerchantID model.ExternalMerchantID

	// MerchantOutletID is the authenticated terminal's outlet. Required: a
	// credential for Outlet A must not read Outlet B checkouts.
	MerchantOutletID model.MerchantOutletID
}

// GetPartnerStatusOutput is the authoritative merchant inquiry projection.
//
// It never includes customer credit, installment offers, provider selection,
// or Financial Core payment identifiers.
type GetPartnerStatusOutput struct {
	// CheckoutSessionToken is the merchant-visible checkout identifier.
	CheckoutSessionToken model.CheckoutSessionToken

	// MerchantOrderID is the merchant-owned order reference.
	MerchantOrderID string

	// Status is the effective merchant-facing checkout status. Open sessions
	// past expires_at are projected as expired without a write.
	Status model.CheckoutSessionStatus

	// AmountMinor is the checkout requested amount in minor units.
	AmountMinor uint64

	// Currency is the checkout currency.
	Currency model.Currency

	// VerificationDeadlineAt is set when Status is verify_pending.
	VerificationDeadlineAt *time.Time

	// CompletedAt is set when Status is completed.
	CompletedAt *time.Time

	// CompletionMethod is set when Status is completed.
	CompletionMethod *model.CheckoutCompletionMethod

	// VerifiedAt is set when completion_method is merchant_verified.
	VerifiedAt *time.Time
}
