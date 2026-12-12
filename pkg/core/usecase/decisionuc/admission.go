package decisionuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// errNewDecisionAdmissionRequired is returned from the Create transaction when
// a NEW Decision would be written but Merchant Reference admission was not
// obtained for the outlet resolved under lock in this attempt. The transaction
// rolls back; Create admits outside the Tx and retries exactly once. Network
// calls never run inside the write transaction.
var errNewDecisionAdmissionRequired = errors.New(
	"decision origination requires merchant reference admission",
)

// outletAdmission identifies a merchant/outlet pair. With admitted set it
// records a Merchant Reference admission obtained outside any transaction;
// otherwise it only names the pair that still needs admission. The zero value
// means no admission was performed.
type outletAdmission struct {
	merchantID model.ExternalMerchantID
	outletID   model.ExternalOutletID
	evidence   extmerchant.AdmissionEvidence
}

// covers reports whether the recorded admission was granted for exactly the
// merchant/outlet resolved inside the write transaction.
func (a outletAdmission) covers(
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) bool {
	return a.evidence.Covers(merchantID, outletID)
}

// admitCreateIfOrigination peeks without locking and admits NEW Decision
// origination through Merchant Reference GetOutlet outside the write Tx.
//
// An existing Decision for the idempotency key is a replay and is never gated:
// replay must remain possible after origination is disabled. When the local
// outlet cannot be resolved, no admission is performed here and the write Tx
// returns the not-found error (or requests admission on a stale peek).
func (uc *UseCase) admitCreateIfOrigination(
	ctx context.Context,
	input CreateInput,
) (outletAdmission, error) {
	const op = "decisionuc.UseCase.admitCreateIfOrigination"

	var (
		outlet     model.MerchantOutlet
		originates bool
	)

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		decisionQ := uc.decision.Conn(conn)

		_, getErr := decisionQ.GetByIdempotencyKey(ctx, input.CheckoutKey)
		if getErr == nil {
			return nil
		}

		if !cerr.IsCode(getErr, cerr.CodeResourceNotFound) {
			return getErr
		}

		outletQ := uc.merchantOutlet.Conn(conn)

		resolved, outletErr := input.PurchaseContext.peekMerchantOutlet(ctx, outletQ)
		if outletErr != nil {
			if cerr.IsCode(outletErr, cerr.CodeResourceNotFound) {
				return nil
			}

			return outletErr
		}

		outlet = resolved
		originates = true

		return nil
	})
	if err != nil {
		return outletAdmission{}, fmt.Errorf("%s: peek decision origination: %w", op, err)
	}

	if !originates {
		return outletAdmission{}, nil
	}

	return uc.admitNewCheckout(ctx, outlet.ExternalMerchantID, outlet.ExternalOutletID, input.PurchaseContext.Channel)
}

// admitNewCheckout fails closed on Merchant Reference before a NEW Decision is
// persisted. It performs a network call and must never run inside a database
// transaction. Cross-service TOCTOU remains: Merchant may revoke after this
// check and before local commit.
func (uc *UseCase) admitNewCheckout(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	channel model.PurchaseChannel,
) (outletAdmission, error) {
	const op = "decisionuc.UseCase.admitNewCheckout"

	evidence, err := extmerchant.AdmitNewCheckout(
		ctx,
		uc.reference,
		merchantID,
		outletID,
		channel,
	)
	if err != nil {
		// An explicit or contradictory denial, or an outlet Merchant does not
		// know, never admits new origination.
		if errors.Is(err, extmerchant.ErrNewCheckoutNotAllowed) ||
			errors.Is(err, extmerchant.ErrReferenceNotFound) {
			return outletAdmission{}, newCheckoutNotAllowedError(err)
		}

		// Transport failure, open circuit breaker, timeout, or a blocked
		// contract: Merchant admission is unknown, so fail closed.
		return outletAdmission{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: %w", op, err))
	}

	return outletAdmission{
		merchantID: merchantID,
		outletID:   outletID,
		evidence:   evidence,
	}, nil
}
