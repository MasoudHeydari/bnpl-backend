package financingplanuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase manages Financing Plans and their versions.
type UseCase struct {
	pool     repo.Pool
	plans    repo.FinancingPlan
	clock    clock.Clock
	receipts repo.CommandReceipts
}

// New constructs the Financing Plan use case.
func New(
	pool repo.Pool,
	plans repo.FinancingPlan,
	clk clock.Clock,
	receipts repo.CommandReceipts,
) (*UseCase, error) {
	const op = "financingplanuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if plans == nil {
		return nil, fmt.Errorf("%s: financing plan repository is required", op)
	}

	if receipts == nil {
		return nil, fmt.Errorf("%s: command receipt repository is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	return &UseCase{
		pool:     pool,
		plans:    plans,
		clock:    clk,
		receipts: receipts,
	}, nil
}

// inTx leases a connection and converts it to a transaction immediately.
func (uc *UseCase) inTx(ctx context.Context, handler repo.TxHandler) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, handler)
	})
}

// runCommand serializes the command UUID before the plan locks and records the
// result in the same transaction. An exact replay does not query today's plan.
func runCommand[T any](
	ctx context.Context,
	uc *UseCase,
	id uuid.UUID,
	actor model.SubjectID,
	operation string,
	intent any,
	mutate func(context.Context, repo.Tx, *T) error,
) (out T, err error) {
	if actor.IsZero() {
		return out, cerr.InvalidArgument(fmt.Errorf("authenticated actor is required"))
	}

	err = uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		out, err = commandreceipt.Run(
			ctx,
			uc.receipts,
			tx,
			id,
			operation,
			intent,
			func() (T, error) {
				var result T
				err := mutate(ctx, tx, &result)
				return result, err
			},
		)

		return err
	})
	if err != nil {
		var zero T
		return zero, err
	}

	return out, nil
}

// mapDomainError classifies model-level failures into public error codes.
// Already classified errors are returned unchanged.
func mapDomainError(err error) error {
	if err == nil {
		return nil
	}

	if _, ok := errors.AsType[*cerr.Error](err); ok {
		return err
	}

	switch {
	case errors.Is(err, model.ErrInvalidFinancingPlan),
		errors.Is(err, model.ErrInvalidFinancingPlanStatus):
		return cerr.InvalidArgument(err)

	case errors.Is(err, model.ErrFinancingPlanVersionImmutable),
		errors.Is(err, model.ErrFinancingPlanVersionNotPublished),
		errors.Is(err, model.ErrFinancingPlanRetired),
		errors.Is(err, model.ErrFinancingPlanCreditKindDisabled):
		return cerr.Conflict(err)

	default:
		return err
	}
}
