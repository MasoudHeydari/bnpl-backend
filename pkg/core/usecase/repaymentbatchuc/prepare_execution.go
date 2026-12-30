package repaymentbatchuc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const collectionPrepareOperation = "collection.prepare"

var errPrepareAlreadyAccepted = errors.New("collection Prepare already accepted")

type collectionPrepareIntent struct {
	BatchID        uuid.UUID `json:"batch_id"`
	Key            string    `json:"key"`
	SnapshotSHA256 string    `json:"snapshot_sha256"`
}

type collectionPrepareAcknowledgement struct {
	CollectionID string `json:"collection_id"`
	Revision     int64  `json:"revision"`
}

// executePrepare gives independently running API and recovery workers one
// dispatch lease for the exact immutable snapshot and FC idempotency key.
// The fresh admission check and dispatch token commit before the remote call.
func (uc *UseCase) executePrepare(
	ctx context.Context,
	row repo.RepaymentBatchRow,
	plan collectionpayment.Plan,
	claim *repo.CollectionReconciliationClaim,
) (extcollection.Result, error) {
	const op = "repaymentbatchuc.UseCase.executePrepare"

	snapshot, err := plan.CanonicalSnapshot()
	if err != nil {
		return extcollection.Result{}, err
	}

	digest := sha256.Sum256(snapshot)
	intent := collectionPrepareIntent{
		BatchID:        row.ID,
		Key:            row.IdempotencyKey,
		SnapshotSHA256: hex.EncodeToString(digest[:]),
	}
	commandID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.collection.prepare.v1:"+row.ID.String()))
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
			Operation: collectionPrepareOperation,
			Intent:    intent,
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

				if current.IdempotencyKey != row.IdempotencyKey || !bytes.Equal(current.Snapshot, row.Snapshot) {
					return cerr.Conflict(fmt.Errorf("%s: immutable collection Prepare identity changed", op))
				}

				if current.FinancialCollectionPaymentID != nil {
					return errPrepareAlreadyAccepted
				}

				if current.Status.IsTerminal() {
					return cerr.Conflict(fmt.Errorf("%s: collection Prepare is no longer authorized", op))
				}

				if prepareNeedsExplicitRetry(current.LastReasonCode) {
					return extcheckout.NewFailure(
						extcheckout.FailureClass(strings.TrimPrefix(*current.LastReasonCode, "prepare_")),
						prepareReviewError(),
					)
				}

				if claim != nil && !claim.Matches(current) {
					return errReconciliationClaimSuperseded
				}

				return nil
			},
			PersistDispatchFailure: func(ctx context.Context, tx repo.Tx, cause error) error {
				return uc.recordPrepareFailureInTx(
					ctx,
					tx,
					row,
					cause,
					claim != nil,
				)
			},
		},
		func(ctx context.Context) (collectionPrepareAcknowledgement, error) {
			dispatched = true
			var err error
			result, err = uc.financial.Prepare(ctx, plan, row.IdempotencyKey)
			sendErr = err
			if err != nil {
				return collectionPrepareAcknowledgement{}, err
			}

			if _, err := uc.validateAndBindSnapshot(ctx, row, result); err != nil {
				return collectionPrepareAcknowledgement{}, prepareAcceptanceFailure(err)
			}

			return collectionPrepareAcknowledgement{CollectionID: result.CollectionPaymentID, Revision: result.SnapshotRevision}, nil
		},
		nil,
	)
	if errors.Is(err, errPrepareAlreadyAccepted) {
		return uc.financial.GetBySource(ctx, row.ID)
	}

	if err != nil {
		if dispatched && sendErr != nil && prepareNeedsExplicitRetry(collectionCommandFailureReason("prepare_", sendErr)) {
			err = errors.Join(err, uc.recordLatePrepareRefusal(
				ctx,
				row,
				commandID,
				dispatchGeneration,
				sendErr,
			))
		}

		return extcollection.Result{}, err
	}

	if !dispatched {
		result, err = uc.financial.GetBySource(ctx, row.ID)
		if err != nil {
			return extcollection.Result{}, err
		}
	}

	if result.CollectionPaymentID != ack.CollectionID || result.SnapshotRevision != ack.Revision {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("%s: collection Prepare acknowledgement differs", op))
	}

	return result, nil
}

// A stale definitive rejection may still prevent another automatic replay
// when the same command has a newer but unacknowledged generation.
func (uc *UseCase) recordLatePrepareRefusal(
	ctx context.Context,
	row repo.RepaymentBatchRow,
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

			return uc.recordPrepareFailureInTx(
				ctx,
				tx,
				row,
				cause,
				true,
			)
		})
	})
}
