package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RecoverConfirmedPointTerminalUpfrontFailures reopens or safely closes previously persisted
// confirmed Point contracts that already have authoritative unsuccessful
// upfront-payment evidence. It does not age out unknown financial work.
func (uc *UseCase) RecoverConfirmedPointTerminalUpfrontFailures(ctx context.Context) (int, error) {
	const op = "checkoutsessionuc.UseCase.RecoverConfirmedPointTerminalUpfrontFailures"

	now := uc.clock.Now().UTC()
	limit := uc.expiryBatchSize
	if limit <= 0 {
		limit = 100
	}

	var contractIDs []model.ContractID
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			ids, listErr := contractQ.ListConfirmedPointTerminalUpfrontFailureContractIDs(ctx, now, limit)
			if listErr != nil {
				return listErr
			}

			contractIDs = ids
			return nil
		})
	})
	if err != nil {
		return 0, fmt.Errorf("%s: list recoverable contracts: %w", op, err)
	}

	recovered := 0
	var batchErr error
	for _, contractID := range contractIDs {
		if err := ctx.Err(); err != nil {
			batchErr = err
			break
		}

		recoverErr := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				return uc.ApplyPointUpfrontPaymentTerminalFailure(ctx, tx, contractID, now)
			})
		})
		if recoverErr != nil {
			stale, staleErr := uc.pointTerminalRecoveryBecameStale(ctx, contractID, recoverErr)
			if staleErr != nil {
				batchErr = errors.Join(
					batchErr,
					fmt.Errorf("%s: recheck contract %s: %w", op, contractID, staleErr),
					uc.deferPointTerminalRecovery(ctx, contractID, now),
				)
				continue
			}

			if stale {
				continue
			}

			batchErr = errors.Join(
				batchErr,
				fmt.Errorf("%s: recover contract %s: %w", op, contractID, recoverErr),
				uc.deferPointTerminalRecovery(ctx, contractID, now),
			)
			continue
		}

		recovered++
	}

	return recovered, batchErr
}
