package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RevokePreparedPointLink revokes all live versions of one exact point root.
// A suspended or terminated point may still revoke its own link. The command
// does not touch Outlet links or any checkout/payment already originated.
func (uc *UseCase) RevokePreparedPointLink(
	ctx context.Context,
	points repo.MerchantAcceptancePoint,
	scope model.MerchantPointPaymentLinkScope,
	rootID model.MerchantPaymentLinkID,
) ([]model.MerchantPaymentLinkID, error) {
	const op = "merchantpaymentlinkuc.UseCase.RevokePreparedPointLink"

	if rootID.IsZero() {
		return nil, linkIDRequiredError()
	}

	var revoked []model.MerchantPaymentLinkID
	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					_, err := uc.lockPointLinkOwner(ctx, tx, points, scope)
					if err != nil {
						return err
					}

					linksQ := uc.paymentLink.Tx(tx)
					pointLinksQ, ok := linksQ.(repo.MerchantPointPaymentLinkTxQueryer)
					if !ok {
						return fmt.Errorf("%s: point payment link storage unavailable", op)
					}

					root, err := pointLinksQ.LockPointVersion(ctx, scope, rootID)
					if err != nil {
						return err
					}

					if root.RootLinkID != rootID || root.Version != 1 {
						return linkOwnershipError(fmt.Errorf("%s: exact root required", op))
					}

					revoked, err = pointLinksQ.RevokePointRoot(ctx, scope, rootID, uc.clock.Now().UTC())
					if err != nil {
						return err
					}

					if len(revoked) == 0 {
						return noActiveLinkError(fmt.Errorf("%s: no live or previously revoked versions", op))
					}

					return nil
				},
			)
		},
	)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return revoked, nil
}
