package creditallocationuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase orchestrates administrative configuration changes. Configuration
// edits and queue authorization are committed in the same transaction.
type UseCase struct {
	pool             repo.Pool
	allocation       repo.CreditAllocation
	receipts         repo.CommandReceipts
	clock            clock.Clock
	installments     initialcreditlimit.Policy
	monthly          initialcreditlimit.Policy
	outbox           repo.Outbox
	idGenerator      identifier.Generator
	auditDestination string
	importMaxItems   int
	managedTerms     bool
}

// New constructs the allocation management use case with product guardrails.
func New(
	pool repo.Pool,
	allocation repo.CreditAllocation,
	clk clock.Clock,
	installments, monthly initialcreditlimit.Policy,
	outbox repo.Outbox,
	idGenerator identifier.Generator,
	auditDestination string,
	importMaxItems int,
	receipts repo.CommandReceipts,
) (*UseCase, error) {
	if pool == nil || allocation == nil || receipts == nil || clk == nil || installments == nil || monthly == nil || outbox == nil || idGenerator == nil || auditDestination == "" {
		return nil, fmt.Errorf("creditallocationuc.New: all dependencies are required")
	}
	if importMaxItems < 1 {
		return nil, fmt.Errorf("creditallocationuc.New: import item limit must be positive")
	}

	return &UseCase{
		pool: pool, allocation: allocation, receipts: receipts, clock: clk,
		installments: installments, monthly: monthly, outbox: outbox,
		idGenerator: idGenerator, auditDestination: auditDestination, importMaxItems: importMaxItems,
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

// UseManagedTerms removes the compiled commercial ceiling from rule authoring.
// The credit-grant transaction enforces the effective typed Policy Maker limit.
func (uc *UseCase) UseManagedTerms() { uc.managedTerms = true }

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
