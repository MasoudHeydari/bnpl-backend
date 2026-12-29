package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/checkoutlifecycle"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ProcessPendingFinancingCancellations resumes timeout compensation from
// persistent checkout state. It never considers timeout itself a cancellation
// receipt. The customer/contract locks and Saga serialize the financial action.
func (uc *UseCase) ProcessPendingFinancingCancellations(ctx context.Context) error {
	var rows []model.CheckoutSession
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var err error
		checkoutSessionQ := uc.checkoutSession.Conn(conn)
		rows, err = checkoutSessionQ.ListPendingFinancingCancellations(ctx, uc.expiryBatchSize)
		return err
	})
	if err != nil {
		return err
	}
	var failures []error
	for _, session := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := uc.contractUC.StartVerificationTimeoutCancellation(ctx, session.ID); err != nil {
			failures = append(failures, fmt.Errorf("start cancellation %s: %w", session.ID, err))
		}
		// A completed Saga may be observed later, even after a restart. The
		// financial result and exposure release were atomic at the contract;
		// this updates only the corresponding checkout and durable outbox.
		err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				now := uc.clock.Now().UTC()
				q := uc.checkoutSession.Tx(tx)
				updated, err := q.FinalizeVerificationCancellation(ctx, session.ID, now)
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					// Rotate blocked rows fairly; no state/financial mutation.
					return q.TouchPendingFinancingCancellation(ctx, session.ID, now)
				}
				if err != nil {
					return err
				}
				return uc.lifecycle.Enqueue(ctx, tx, updated, checkoutlifecycle.EventTypeCanceled, now)
			})
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("finalize cancellation %s: %w", session.ID, err))
		}
	}
	return errors.Join(failures...)
}
