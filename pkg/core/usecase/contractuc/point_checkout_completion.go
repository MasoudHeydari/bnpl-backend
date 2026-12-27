package contractuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// completeRecognizedPointCheckoutTx shares the automatic completion write with
// outlet Payment Links. The Point has no partner order/webhook lifecycle; the
// exact committed confirmation and FC entitlement gate the shared transition.
// This executes only in the financial recognition transaction after exposure.
func (uc *UseCase) completeRecognizedPointCheckoutTx(
	ctx context.Context,
	tx repo.Tx,
	contract model.Contract,
	now time.Time,
) error {
	const op = "contractuc.UseCase.completeRecognizedPointCheckoutTx"

	if contract.PointCheckoutSessionID == nil {
		return nil
	}

	sessionQ := uc.checkoutSession.Tx(tx)
	_, err := sessionQ.MarkCompletedAutomatic(ctx, *contract.PointCheckoutSessionID, now.UTC())
	if err != nil {
		return fmt.Errorf("%s: persist recognized checkout completion: %w", op, err)
	}

	return nil
}
