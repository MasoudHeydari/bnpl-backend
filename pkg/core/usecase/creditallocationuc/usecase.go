package creditallocationuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase orchestrates administrative configuration changes. Configuration
// edits and queue authorization are committed in the same transaction.
type UseCase struct {
	pool             repo.Pool
	allocation       repo.CreditAllocation
	receipts         repo.CommandReceipts
	clock            clock.Clock
	outbox           repo.Outbox
	idGenerator      identifier.Generator
	auditDestination string
	importMaxItems   int
}

// New constructs the allocation management use case with product guardrails.
func New(
	pool repo.Pool,
	allocation repo.CreditAllocation,
	clk clock.Clock,
	outbox repo.Outbox,
	idGenerator identifier.Generator,
	auditDestination string,
	importMaxItems int,
	receipts repo.CommandReceipts,
) (*UseCase, error) {
	const op = "creditallocationuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if allocation == nil {
		return nil, fmt.Errorf("%s: allocation repository is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if outbox == nil {
		return nil, fmt.Errorf("%s: outbox repository is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: ID generator is required", op)
	}

	if auditDestination == "" {
		return nil, fmt.Errorf("%s: audit destination is required", op)
	}

	if importMaxItems < 1 {
		return nil, fmt.Errorf("%s: import item limit must be positive", op)
	}

	if receipts == nil {
		return nil, fmt.Errorf("%s: command receipt repository is required", op)
	}

	return &UseCase{
		pool:             pool,
		allocation:       allocation,
		receipts:         receipts,
		clock:            clk,
		outbox:           outbox,
		idGenerator:      idGenerator,
		auditDestination: auditDestination,
		importMaxItems:   importMaxItems,
	}, nil
}

func (uc *UseCase) tx(ctx context.Context, write bool, fn func(context.Context, repo.Tx, repo.CreditAllocationTxQueryer) error) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.allocation.Tx(tx)
			if err := q.LockConfiguration(ctx, write); err != nil {
				return err
			}
			return fn(ctx, tx, q)
		})
	})
}

// runConfigurationCommand acquires the command fence before the configuration
// fence. Only new commands need the latter or may mutate allocation state.
func runConfigurationCommand[T any](ctx context.Context, uc *UseCase, commandID uuid.UUID,
	operation string, intent any, mutate func(context.Context, repo.Tx, repo.CreditAllocationTxQueryer) (T, error),
) (out T, err error) {
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			out, err = commandreceipt.Run(
				ctx,
				uc.receipts,
				tx,
				commandID,
				operation,
				intent,
				func() (T, error) {
					q := uc.allocation.Tx(tx)
					if err := q.LockConfiguration(ctx, true); err != nil {
						var zero T
						return zero, err
					}

					return mutate(ctx, tx, q)
				},
			)
			return err
		})
	})
	if err != nil {
		var zero T
		return zero, err
	}

	return out, nil
}
