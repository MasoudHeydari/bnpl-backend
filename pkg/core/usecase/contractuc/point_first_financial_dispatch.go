package contractuc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// requireNewPointFinancialDispatch checks the exact publication and current
// Point/channel under the existing merchant fence. It authorizes only a new
// financial dispatch; historical claims and already-started work use recovery.
func (uc *UseCase) requireNewPointFinancialDispatch(ctx context.Context, tx repo.Tx, contract model.Contract) error {
	sessionsQ := uc.checkoutSession.Tx(tx)
	reader, ok := sessionsQ.(repo.CheckoutSessionPointTxQueryer)
	if !ok {
		return pointCheckoutFinancialAdmissionUnavailable()
	}

	lock, ok := sessionsQ.(repo.PointCheckoutRetryTxQueryer)
	if !ok {
		return pointCheckoutFinancialAdmissionUnavailable()
	}

	claim, err := reader.ReadPointFinancialConfirmationByContract(ctx, contract.ID)
	if err != nil {
		return err
	}

	if !pointConfirmationMatchesContract(claim, contract) {
		return pointCheckoutFinancialAdmissionUnavailable()
	}

	return lock.LockPointRetrySource(ctx, claim, true)
}

// pointJournalFirstDispatchFence binds a new money-related command to current
// local authority before its durable dispatch token commits. A dispatched
// identity can recover its exact historical request even after suspension.
func (uc *UseCase) pointJournalFirstDispatchFence(commandID uuid.UUID, contract model.Contract) func(context.Context, repo.Tx) error {
	if contract.PointCheckoutSessionID == nil {
		return nil
	}

	return func(ctx context.Context, tx repo.Tx) error {
		const op = "contractuc.UseCase.pointJournalFirstDispatchFence"
		row, err := uc.financialExecutions.Lock(ctx, tx, commandID)
		if err != nil {
			return err
		}

		var tokens map[string]uuid.UUID
		if len(row.DispatchTokens) != 0 {
			err = json.Unmarshal(row.DispatchTokens, &tokens)
			if err != nil {
				return fmt.Errorf("%s: decode dispatch proof: %w", op, err)
			}
		}
		if len(tokens) != 0 {
			return nil
		}

		contractQ := uc.contract.Tx(tx)
		current, err := contractQ.LockByID(ctx, contract.ID)
		if err != nil {
			return err
		}

		if !current.AllowsCheckoutPaymentInitiationAt(uc.clock.Now().UTC()) {
			return cerr.Conflict(fmt.Errorf("%s: Point contract no longer authorizes a first dispatch", op))
		}

		return uc.requireNewPointFinancialDispatch(ctx, tx, current)
	}
}
