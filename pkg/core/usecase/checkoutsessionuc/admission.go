package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// errPartnerOriginationAdmissionRequired is returned from the create transaction
// when a new Partner checkout would be written but Merchant Reference admission
// was not performed for this attempt. The transaction must roll back; callers
// admit outside the Tx and retry once.
var errPartnerOriginationAdmissionRequired = errors.New(
	"partner checkout origination requires merchant reference admission",
)

// admitPartnerCreateIfOrigination peeks without locking, then admits new Partner
// checkout origination via Merchant Reference GetOutlet outside the write Tx.
//
// A positive peek is not a guarantee: if the write path later discovers it must
// originate, it returns errPartnerOriginationAdmissionRequired so CreatePartner
// can admit and retry. Network calls never run inside the write transaction.
func (uc *UseCase) admitPartnerCreateIfOrigination(
	ctx context.Context,
	request CheckoutSessionRequest,
	channel model.PurchaseChannel,
) (extmerchant.AdmissionEvidence, error) {
	const op = "checkoutsessionuc.UseCase.admitPartnerCreateIfOrigination"

	var wouldOriginate bool

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var peekErr error
		wouldOriginate, peekErr = uc.partnerCreateWouldOriginate(ctx, conn, request)
		return peekErr
	})
	if err != nil {
		return extmerchant.AdmissionEvidence{}, fmt.Errorf("%s: peek partner create: %w", op, err)
	}

	if !wouldOriginate {
		return extmerchant.AdmissionEvidence{}, nil
	}

	return uc.admitPartnerNewCheckout(
		ctx,
		request.ExternalMerchantID,
		request.ExternalOutletID,
		channel,
	)
}

// partnerCreateWouldOriginate reports whether a Partner create would open a new
// checkout attempt under request (idempotency key / merchant order), without
// locking rows.
func (uc *UseCase) partnerCreateWouldOriginate(
	ctx context.Context,
	conn repo.Conn,
	request CheckoutSessionRequest,
) (bool, error) {
	const op = "checkoutsessionuc.UseCase.partnerCreateWouldOriginate"

	merchantProfileQ := uc.merchantProfile.Conn(conn)
	sessionQ := uc.checkoutSession.Conn(conn)

	profile, err := merchantProfileQ.GetByMerchantID(ctx, request.ExternalMerchantID)
	if err != nil {
		return false, fmt.Errorf("%s: load merchant profile: %w", op, err)
	}

	existing, err := sessionQ.GetByMerchantIdempotencyKey(ctx, profile.ID, request.EffectiveIdempotencyKey())
	if err == nil {
		return false, nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return false, fmt.Errorf("%s: lookup idempotency key: %w", op, err)
	}

	existing, err = sessionQ.GetByMerchantOrderID(ctx, profile.ID, request.MerchantOrderID)
	if err == nil {
		// Do not classify another outlet's order by its financial state. The
		// transactional path will return the same opaque order conflict.
		outletQ := uc.merchantOutlet.Conn(conn)
		outlet, err := outletQ.GetByID(ctx, existing.MerchantOutletID)
		if err != nil {
			return false, fmt.Errorf("%s: resolve order outlet: %w", op, err)
		}

		if outlet.ExternalOutletID != request.ExternalOutletID {
			return false, nil
		}

		// Active attempt → replay. Financially successful → conflict (no new
		// origination). Other terminal rows fall through to new attempt.
		if existing.Status.IsActiveCheckoutAttempt() || existing.Status.IsFinanciallySuccessful() {
			return false, nil
		}

		return true, nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return false, fmt.Errorf("%s: lookup merchant order: %w", op, err)
	}

	return true, nil
}

// admitPartnerNewCheckout fails closed on Merchant Reference GetOutlet before a
// new Partner checkout is written. Cross-service TOCTOU remains: Merchant may
// revoke after this check and before local commit; local outlet locks still
// enforce BNPL ownership inside the write transaction.
func (uc *UseCase) admitPartnerNewCheckout(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	channel model.PurchaseChannel,
) (extmerchant.AdmissionEvidence, error) {
	const op = "checkoutsessionuc.UseCase.admitPartnerNewCheckout"

	evidence, err := extmerchant.AdmitNewCheckout(
		ctx,
		uc.reference,
		merchantID,
		outletID,
		channel,
	)
	if err != nil {
		if errors.Is(err, extmerchant.ErrNewCheckoutNotAllowed) || errors.Is(err, extmerchant.ErrReferenceNotFound) {
			return extmerchant.AdmissionEvidence{}, newCheckoutNotAllowedError(fmt.Errorf("%s: %w", op, err))
		}

		return extmerchant.AdmissionEvidence{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: %w", op, err))
	}

	return evidence, nil
}

// admitSessionOrigination requires Merchant Reference new-checkout admission for
// the outlet that owns session before a new credit obligation (Contract) is
// originated by Confirm. It resolves the outlet's external identities with a
// non-locking read, then calls Merchant Reference outside any transaction. It
// fails closed on denial and on Reference errors.
//
// Cross-service TOCTOU remains: Merchant may revoke after this check and before
// the local claim commits.
func (uc *UseCase) admitSessionOrigination(
	ctx context.Context,
	session model.CheckoutSession,
) (extmerchant.AdmissionEvidence, error) {
	const op = "checkoutsessionuc.UseCase.admitSessionOrigination"

	channel := session.PurchaseChannel
	if !channel.IsValid() {
		return extmerchant.AdmissionEvidence{}, invalidStoredPurchaseChannelError(op)
	}

	var outlet model.MerchantOutlet

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		outletQ := uc.merchantOutlet.Conn(conn)

		var outletErr error
		outlet, outletErr = outletQ.GetByID(ctx, session.MerchantOutletID)

		return outletErr
	})
	if err != nil {
		return extmerchant.AdmissionEvidence{}, fmt.Errorf("%s: load session outlet: %w", op, err)
	}

	evidence, err := extmerchant.AdmitNewCheckout(
		ctx,
		uc.reference,
		outlet.ExternalMerchantID,
		outlet.ExternalOutletID,
		channel,
	)
	if err != nil {
		if errors.Is(err, extmerchant.ErrNewCheckoutNotAllowed) ||
			errors.Is(err, extmerchant.ErrReferenceNotFound) {
			return extmerchant.AdmissionEvidence{}, newCheckoutNotAllowedError(fmt.Errorf("%s: %w", op, err))
		}

		// Transport failure, open circuit breaker, timeout, or blocked
		// contract: Merchant admission is unknown — fail closed.
		return extmerchant.AdmissionEvidence{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: %w", op, err))
	}

	return evidence, nil
}
