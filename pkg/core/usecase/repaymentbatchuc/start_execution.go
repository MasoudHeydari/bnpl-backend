package repaymentbatchuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const collectionStartOperation = "collection.start"

var errStartRequiresExplicitRetry = errors.New("collection Start requires explicit retry")
var errReconciliationClaimSuperseded = errors.New("collection reconciliation claim superseded")

// collectionStartAcknowledgement records immutable receipt identity only. A
// provider redirect and the mutable lifecycle observation must be read afresh
// from FC if an earlier Start was already acknowledged.
type collectionStartAcknowledgement struct {
	CollectionID string `json:"collection_id"`
	Revision     int64  `json:"revision"`
}

// executeStart serializes all API and worker dispatches for the same batch
// independently of the reconciliation queue lease. The immutable first Start
// binding, the execution lease and the dispatch token commit together.
func (uc *UseCase) executeStart(
	ctx context.Context,
	row repo.RepaymentBatchRow,
	command startCommand,
	explicitRetry bool,
	claim *repo.CollectionReconciliationClaim,
) (extcollection.Result, error) {
	const op = "repaymentbatchuc.UseCase.executeStart"

	payload, fingerprint, err := command.encode()
	if err != nil {
		return extcollection.Result{}, cerr.InvalidArgument(err)
	}

	commandID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.collection.start.v1:"+row.ID.String()))
	var result extcollection.Result
	var dispatched bool
	var dispatchGeneration int64
	var sendErr error
	ack, err := commandreceipt.RunExclusiveWithEvidence(
		ctx,
		uc.pool,
		uc.executions,
		commandreceipt.ExecutionRequest{
			CommandID: commandID,
			Operation: collectionStartOperation,
			Intent:    command,
			Policy:    commandreceipt.ReplayExactIdempotent,
			Clock:     uc.clock,
			Lease:     reconciliationClaimDuration,
			BindDispatch: func(ctx context.Context, tx repo.Tx) error {
				execution, err := uc.executions.Lock(ctx, tx, commandID)
				if err != nil {
					return err
				}

				dispatchGeneration = execution.Generation
				batchesQ := uc.batches.Tx(tx)
				current, err := batchesQ.LockByID(ctx, row.ID)
				if err != nil {
					return err
				}

				if current.Status.IsTerminal() || current.Status == model.ManualReviewRepaymentBatchStatus ||
					current.SnapshotExpiresAt == nil || !uc.now().Before(*current.SnapshotExpiresAt) ||
					current.FinancialCollectionPaymentID == nil || *current.FinancialCollectionPaymentID != command.CollectionID ||
					current.SnapshotRevision != command.Revision {
					return cerr.Conflict(fmt.Errorf("%s: collection Start is no longer authorized", op))
				}

				if startNeedsExplicitRetry(current.LastReasonCode) {
					// Only an API caller which freshly observed the never-bound
					// snapshot may resume the exact rejected command. Do not let
					// another concurrent retry erase a newly recorded refusal.
					if !explicitRetry || current.Version != row.Version {
						return cerr.Conflict(errStartRequiresExplicitRetry)
					}
				}

				now := uc.now()
				pollAt := now
				if claim != nil {
					if !claim.Matches(current) {
						return errReconciliationClaimSuperseded
					}
					pollAt = claim.ClaimUntil
				}

				_, err = batchesQ.BindStart(
					ctx,
					current.ID,
					command.Key,
					fingerprint,
					payload,
					now,
					pollAt,
				)
				return err
			},
			PersistDispatchFailure: func(ctx context.Context, tx repo.Tx, cause error) error {
				return uc.recordStartFailure(
					ctx,
					tx,
					row,
					command,
					cause,
					claim != nil,
				)
			},
		},
		func(ctx context.Context) (collectionStartAcknowledgement, error) {
			dispatched = true
			var err error
			result, err = uc.financial.Start(
				ctx,
				command.CollectionID,
				command.Key,
				command.Provider,
				command.URLs,
				command.Revision,
			)
			sendErr = err
			if err != nil {
				return collectionStartAcknowledgement{}, err
			}

			// Validate financial identity before acknowledging transport
			// completion. The authoritative lifecycle remains Get/observeStatus.
			if _, err := uc.validateAndBindSnapshot(ctx, row, result); err != nil {
				return collectionStartAcknowledgement{}, err
			}

			return collectionStartAcknowledgement{CollectionID: result.CollectionPaymentID, Revision: result.SnapshotRevision}, nil
		},
		nil,
	)
	if err != nil {
		if dispatched && sendErr != nil && startNeedsExplicitRetry(startFailureReason(sendErr)) {
			// A refusal may arrive after lease takeover. It is evidence about
			// this immutable command, not authorization to erase the newer
			// execution or its successful acknowledgement.
			err = errors.Join(err, uc.recordLateStartRefusal(
				ctx,
				row,
				command,
				commandID,
				dispatchGeneration,
				sendErr,
			))
		}

		return extcollection.Result{}, err
	}

	if ack.CollectionID != command.CollectionID || ack.Revision != command.Revision {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("%s: collection Start acknowledgement differs", op))
	}

	if !dispatched {
		return uc.financial.GetByID(ctx, command.CollectionID)
	}

	return result, nil
}

// recordLateStartRefusal retains an out-of-order definitive rejection after a
// lease takeover, while the exact command remains unacknowledged. It does not
// mutate the newer execution lease or reopen authoritative financial evidence.
func (uc *UseCase) recordLateStartRefusal(
	ctx context.Context,
	row repo.RepaymentBatchRow,
	command startCommand,
	commandID uuid.UUID,
	generation int64,
	cause error,
) error {
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	return uc.pool.Conn(persistCtx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			execution, err := uc.executions.Lock(ctx, tx, commandID)
			if err != nil {
				return err
			}

			if execution.Generation <= generation || execution.Status == repo.FinancialCommandSucceeded ||
				execution.HasFinancialConflict() {
				return nil
			}

			return uc.recordStartFailure(
				ctx,
				tx,
				row,
				command,
				cause,
				true,
			)
		})
	})
}

// recordStartFailure runs under the execution generation/token fence, taking
// the current batch lock rather than using the stale pre-RPC row version. A
// queue claim cannot erase a definitive refusal or reopen a terminal outcome.
func (uc *UseCase) recordStartFailure(
	ctx context.Context,
	tx repo.Tx,
	row repo.RepaymentBatchRow,
	command startCommand,
	cause error,
	preserveSchedule bool,
) error {
	const op = "repaymentbatchuc.UseCase.recordStartFailure"

	batchesQ := uc.batches.Tx(tx)
	current, err := batchesQ.LockByID(ctx, row.ID)
	if err != nil {
		return err
	}

	if current.Status.IsTerminal() || current.Status == model.ManualReviewRepaymentBatchStatus ||
		current.Status == model.AccountingPendingRepaymentBatchStatus {
		return nil
	}

	bound, err := startCommandFromRow(current)
	if err != nil || bound != command {
		return cerr.Conflict(fmt.Errorf("%s: immutable collection Start identity changed", op))
	}

	reason := startFailureReason(cause)
	if startNeedsExplicitRetry(current.LastReasonCode) {
		reason = current.LastReasonCode
	}

	poll := uc.now().Add(defaultReconciliationInterval)
	if startNeedsExplicitRetry(reason) {
		poll = uc.now().Add(maxReconciliationBackoff)
	}

	nextPoll := &poll
	if preserveSchedule {
		nextPoll = current.NextReconciliationAt
	}

	_, err = batchesQ.Advance(
		ctx,
		current.ID,
		current.Version,
		model.ReconcilingRepaymentBatchStatus,
		current.FinancialCollectionPaymentID,
		current.SnapshotRevision,
		nextPoll,
		reason,
		uc.now(),
		false,
	)
	return err
}
