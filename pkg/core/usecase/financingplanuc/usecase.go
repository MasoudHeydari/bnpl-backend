package financingplanuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase manages Financing Plans and their versions.
type UseCase struct {
	pool  repo.Pool
	plans repo.FinancingPlan
	clock clock.Clock
}

// New constructs the Financing Plan use case.
func New(
	pool repo.Pool,
	plans repo.FinancingPlan,
	clk clock.Clock,
) (*UseCase, error) {
	const op = "financingplanuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if plans == nil {
		return nil, fmt.Errorf("%s: financing plan repository is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	return &UseCase{
		pool:  pool,
		plans: plans,
		clock: clk,
	}, nil
}

// inTx leases a connection and converts it to a transaction immediately.
func (uc *UseCase) inTx(ctx context.Context, handler repo.TxHandler) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, handler)
	})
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
