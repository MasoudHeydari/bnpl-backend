package sagaexecutoruc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ProcessDue claims and executes a batch of due Saga instances. Each Saga is
// processed independently so one failure does not roll back the rest of the
// claimed batch.
func (uc *UseCase) ProcessDue(ctx context.Context) error {
	const op = "sagaexecutoruc.UseCase.ProcessDue"

	if err := uc.Validate(); err != nil {
		return err
	}

	now := uc.clock.Now().UTC()
	var instances []model.SagaInstance
	if err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		sagasQ := uc.sagas.Conn(conn)
		claimed, err := sagasQ.ClaimDue(
			ctx,
			uc.WorkerID,
			uc.BatchSize,
			now,
			uc.LeaseDuration,
		)
		if err != nil {
			return err
		}

		instances = claimed
		return nil

	}); err != nil {
		return fmt.Errorf("%s: claim due sagas: %w", op, err)
	}

	var batchErr error
	for _, instance := range instances {
		if err := uc.executeClaimed(ctx, instance); err != nil {
			batchErr = errors.Join(batchErr, fmt.Errorf("%s: execute saga %s: %w", op, instance.ID, err))
		}
	}

	return batchErr
}
