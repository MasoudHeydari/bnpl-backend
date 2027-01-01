package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CancelPublishedPointCheckoutSession is an authenticated self-service terminal
// command. It accepts only the exact Point with resolved unsuccessful cash
// attempts; revocation never excludes a historical buyer from safe termination.
func (uc *UseCase) CancelPublishedPointCheckoutSession(
	ctx context.Context,
	in PublishedPointCheckoutSessionInput,
) (CancelOutput, error) {
	const op = "checkoutsessionuc.UseCase.CancelPublishedPointCheckoutSession"

	stored, err := uc.ownedPublishedPointBuyerSession(ctx, in)
	if err != nil {
		return CancelOutput{}, err
	}

	if !stored.FinancialClaim || stored.Session.ContractID == nil {
		return CancelOutput{}, checkoutSessionNotCancelableError(fmt.Errorf("%s: no confirmed purchase to cancel", op))
	}

	if stored.Session.Status != model.CanceledCheckoutSessionStatus {
		err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				return uc.applyPointUpfrontFailure(ctx, tx, *stored.Session.ContractID, uc.clock.Now().UTC(), &cancelPointPurchase{
					Subject: in.Subject, Source: stored.Source,
				})
			})
		})
		if err != nil {
			return CancelOutput{}, err
		}

		stored, err = uc.ownedPublishedPointBuyerSession(ctx, in)
		if err != nil {
			return CancelOutput{}, err
		}
	}

	returnURL, err := merchantReturnURL(stored.Session)
	if err != nil {
		return CancelOutput{}, err
	}

	return CancelOutput{Session: stored.Session, ReturnURL: returnURL}, nil
}
