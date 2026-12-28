package sagaexecutoruc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ExecuteByID claims and executes one runnable Saga instance.
func (uc *UseCase) ExecuteByID(ctx context.Context, id model.SagaID) error {
	const op = "sagaexecutoruc.UseCase.ExecuteByID"

	if err := uc.Validate(); err != nil {
		return err
	}

	now := uc.clock.Now().UTC()
	var instance model.SagaInstance
	if err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		sagasQ := uc.sagas.Conn(conn)
		claimed, err := sagasQ.ClaimByID(
			ctx,
			id,
			uc.WorkerID,
			now,
			uc.LeaseDuration,
		)
		if err != nil {
			return err
		}

		instance = claimed
		return nil

	}); err != nil {
		return fmt.Errorf("%s: claim saga %s: %w", op, id, err)
	}

	return uc.executeClaimed(ctx, instance)
}
