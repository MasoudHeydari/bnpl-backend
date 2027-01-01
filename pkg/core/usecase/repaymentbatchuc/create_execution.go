package repaymentbatchuc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const collectionCreateOperation = "collection.create"

var errReconciliationClaimSuperseded = errors.New("collection reconciliation claim superseded")
var errCreateAlreadyAccepted = errors.New("collection Create already accepted")

type collectionCreateAcknowledgement struct {
	CollectionID string `json:"collection_id"`
	Revision     int64  `json:"revision"`
}

// executeCreate gives independently running API and recovery workers one
// dispatch lease for the exact immutable snapshot and FC idempotency key.
// The fresh admission check and dispatch token commit before the remote call.
func (uc *UseCase) executeCreate(
	ctx context.Context,
	row repo.RepaymentBatchRow,
	claim *repo.CollectionReconciliationClaim, explicitRetry bool,
) (extcollection.Result, error) {
	const op = "repaymentbatchuc.UseCase.executeCreate"

	intent, err := createCommandFromRow(row)
	if err != nil {
		return extcollection.Result{}, err
	}
	plan, err := planFromRow(row)
	if err != nil {
		return extcollection.Result{}, err
	}
	input := extcollection.CreateInput{Plan: plan, IdempotencyKey: intent.Key, ProviderCode: intent.Provider, URLs: intent.URLs}

	commandID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.collection.create.v1:"+row.ID.String()))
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
			Operation: collectionCreateOperation,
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

				if current.IdempotencyKey != row.IdempotencyKey || current.CreateFingerprint != row.CreateFingerprint || !bytes.Equal(current.Snapshot, row.Snapshot) {
					return cerr.Conflict(fmt.Errorf("%s: immutable collection Create identity changed", op))
				}

				if current.FinancialCollectionPaymentID != nil {
					return errCreateAlreadyAccepted
				}

				if current.Status.IsTerminal() {
					return cerr.Conflict(fmt.Errorf("%s: collection Create is no longer authorized", op))
				}

				if createNeedsExplicitRetry(current.LastReasonCode) && (!explicitRetry || current.Version != row.Version) {
					return extcheckout.NewFailure(
						extcheckout.FailureClass(strings.TrimPrefix(*current.LastReasonCode, "create_")),
						createReviewError(),
					)
				}

				if claim != nil && !claim.Matches(current) {
					return errReconciliationClaimSuperseded
				}

				// Only a command with a committed earlier dispatch token may
				// recover without rechecking mutable customer authorization.
				var tokens map[string]json.RawMessage
				if len(execution.DispatchTokens) > 0 {
					if err := json.Unmarshal(execution.DispatchTokens, &tokens); err != nil {
						return err
					}
				}
				if len(tokens) == 0 {
					if err := batchesQ.AuthorizeCreate(ctx, current.ID); err != nil {
						return err
					}
				}
				if explicitRetry && createNeedsExplicitRetry(current.LastReasonCode) {
					_, err := batchesQ.Advance(ctx, current.ID, current.Version, current.Status, nil, 0, current.NextReconciliationAt, nil, uc.now(), false)
					if err != nil {
						return err
					}
				}
				return nil
			},
			PersistDispatchFailure: func(ctx context.Context, tx repo.Tx, cause error) error {
				return uc.recordCreateFailureInTx(
					ctx,
					tx,
					row,
					cause,
					claim != nil,
				)
			},
		},
		func(ctx context.Context) (collectionCreateAcknowledgement, error) {
			dispatched = true
			var err error
			result, err = uc.financial.Create(ctx, input)
			sendErr = err
			if err != nil {
				return collectionCreateAcknowledgement{}, err
			}

			if _, err := uc.validateAndBindSnapshot(ctx, row, result); err != nil {
				return collectionCreateAcknowledgement{}, createAcceptanceFailure(err)
			}

			return collectionCreateAcknowledgement{CollectionID: result.CollectionPaymentID, Revision: result.SnapshotRevision}, nil
		},
		nil,
	)
	if errors.Is(err, errCreateAlreadyAccepted) {
		return uc.financial.GetBySource(ctx, row.ID)
	}

	if err != nil {
		if dispatched && sendErr != nil && createNeedsExplicitRetry(collectionCommandFailureReason("create_", sendErr)) {
			err = errors.Join(err, uc.recordLateCreateRefusal(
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
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("%s: collection Create acknowledgement differs", op))
	}

	return result, nil
}

// A stale definitive rejection may still prevent another automatic replay
// when the same command has a newer but unacknowledged generation.
func (uc *UseCase) recordLateCreateRefusal(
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

			return uc.recordCreateFailureInTx(
				ctx,
				tx,
				row,
				cause,
				true,
			)
		})
	})
}
