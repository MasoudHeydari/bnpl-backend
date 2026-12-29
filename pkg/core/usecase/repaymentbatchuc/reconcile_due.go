package repaymentbatchuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ReconcileDue is suitable for an in-process scheduled job. Multiple workers
// may inspect the same row; optimistic versioning and an atomic local applier
// prevent duplicated local principal release.
func (uc *UseCase) ReconcileDue(ctx context.Context, limit int) error {
	if limit < 1 {
		return cerr.InvalidArgument(fmt.Errorf("limit must be positive"))
	}

	var due []repo.RepaymentBatchRow
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		batchesQ := uc.batches.Conn(conn)
		var findErr error
		due, findErr = batchesQ.ListReconciliationDue(ctx, uc.now(), limit)
		return findErr
	})
	if err != nil {
		return err
	}

	failures := uc.recoverCollectionSepCommands(ctx, limit)
	for _, row := range due {
		if _, err := uc.Reconcile(ctx, row.ID); err != nil {
			failures = errors.Join(failures, fmt.Errorf("reconcile batch %s: %w", row.ID, err))
		}
	}

	return failures
}
