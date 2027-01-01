package repaymentbatchuc

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreateDurably persists one full immutable Create command and claims before FC.
// A lost acknowledgement is recovered with the same source, settings and key.
func (uc *UseCase) CreateDurably(ctx context.Context, input extcollection.CreateInput) (extcollection.Result, error) {
	plan, key := input.Plan, input.IdempotencyKey
	command, err := newCreateCommand(input)
	if err != nil {
		if errors.Is(err, extcollection.ErrBusinessPartnerPayerNotSupported) {
			return extcollection.Result{}, businessPartnerPayerNotSupportedError(err)
		}
		return extcollection.Result{}, err
	}
	commandBody, fingerprint, err := command.encode()
	if err != nil {
		return extcollection.Result{}, err
	}

	payload, err := plan.CanonicalSnapshot()
	if err != nil {
		return extcollection.Result{}, err
	}

	now := uc.now()
	row := repo.RepaymentBatchRow{
		ID: plan.ID, CustomerID: plan.CustomerID, ExternalCustomerID: plan.ExternalCustomerID,
		IdempotencyKey: key, Snapshot: payload, Currency: plan.Currency,
		CreateRequest: commandBody, CreateFingerprint: fingerprint,
		TotalAmountMinor: plan.TotalMinor, Status: model.CreatedRepaymentBatchStatus,
		NextReconciliationAt: &now, CreatedAt: now, UpdatedAt: now,
	}
	ids := make([]model.InstallmentID, 0, len(plan.Items))
	for _, item := range plan.Items {
		ids = append(ids, item.InstallmentID)
	}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.batches.Tx(tx)
			existing, getErr := q.GetByCustomerAndIdempotencyKey(ctx, plan.CustomerID, key)
			if getErr == nil {
				prior, decodeErr := planFromRow(existing)
				if decodeErr != nil {
					return decodeErr
				}
				canonical, encodeErr := prior.CanonicalSnapshot()
				if encodeErr != nil {
					return encodeErr
				}
				priorCommand, commandErr := createCommandFromRow(existing)
				if commandErr != nil || priorCommand != command || existing.ID != plan.ID || !bytes.Equal(canonical, payload) {
					return cerr.Conflict(fmt.Errorf("repayment idempotency key reused with different snapshot"))
				}

				row = existing
				return nil
			}

			if !cerr.IsCode(getErr, cerr.CodeResourceNotFound) {
				return getErr
			}

			// Historical single-payment snapshots retain their exact bytes for
			// observation and recovery; new admission has only one public mode.
			if plan.SinglePaymentChannel != nil {
				return cerr.InvalidArgument(fmt.Errorf("legacy single repayment mode cannot admit a new collection"))
			}
			if err := plan.ValidateNewPaymentLimits(); err != nil {
				return err
			}

			if err := uc.financial.ValidateCreate(input); err != nil {
				return err
			}
			var createErr error
			row, createErr = q.Create(ctx, row, ids, uc.clock.BusinessLocation())
			return createErr
		})
	})
	if err != nil {
		return extcollection.Result{}, err
	}

	// Replays with a bound identity are observation-only. Without a binding,
	// the existing journal authorizes only the exact original command.
	if row.FinancialCollectionPaymentID != nil {
		result, err := uc.Reconcile(ctx, row.ID)
		if err != nil {
			return result, err
		}
		return uc.customerActionResult(ctx, row.ID, result)
	}
	if createNeedsExplicitRetry(row.LastReasonCode) {
		return extcollection.Result{}, createReviewError()
	}
	result, err := uc.executeCreate(ctx, row, nil, false)
	if err != nil {
		return extcollection.Result{}, err
	}
	result, err = uc.applyCollectionObservation(ctx, row, plan, result, nil)
	if err != nil {
		return result, err
	}
	return uc.customerActionResult(ctx, row.ID, result)
}

// Only invalid immutable evidence proves a deterministic acceptance conflict.
// A database timeout or transaction conflict after a remote response is an
// ambiguous local persistence failure and must remain eligible for lookup.
func createAcceptanceFailure(err error) error {
	if errors.Is(err, errReconciliationEvidenceConflict) {
		return extcheckout.NewFailure(extcheckout.FailureClassPermanentConflict, err)
	}

	return err
}

// A write rejection must be durable before a worker may consider resending the
// same immutable Create. Even a permanent failure proves no monetary outcome;
// continue read-only source lookup and retain the installment claim.
func createNeedsExplicitRetry(reason *string) bool {
	return collectionCommandNeedsExplicitRetry("create_", reason)
}

func (uc *UseCase) recordCreateFailure(ctx context.Context, row repo.RepaymentBatchRow, cause error, claim *repo.CollectionReconciliationClaim) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return uc.recordCreateFailureInTx(
				ctx,
				tx,
				row,
				cause,
				claim != nil,
			)
		})
	})
}

func (uc *UseCase) recordCreateFailureInTx(
	ctx context.Context,
	tx repo.Tx,
	row repo.RepaymentBatchRow,
	cause error,
	preserveSchedule bool,
) error {
	const op = "repaymentbatchuc.UseCase.recordCreateFailure"
	reason := collectionCommandFailureReason("create_", cause)
	q := uc.batches.Tx(tx)
	current, err := q.LockByID(ctx, row.ID)
	if err != nil {
		return err
	}

	if current.FinancialCollectionPaymentID != nil || current.Status.IsTerminal() {
		// A valid concurrent acceptance outranks any earlier rejection.
		return nil
	}

	if current.IdempotencyKey != row.IdempotencyKey || current.CreateFingerprint != row.CreateFingerprint || !bytes.Equal(current.Snapshot, row.Snapshot) {
		return cerr.Conflict(fmt.Errorf("%s: immutable collection identity changed", op))
	}

	if createNeedsExplicitRetry(current.LastReasonCode) {
		reason = current.LastReasonCode
	}

	poll := uc.now().Add(defaultReconciliationInterval)
	if createNeedsExplicitRetry(reason) {
		poll = uc.now().Add(maxReconciliationBackoff)
	}

	nextPoll := &poll
	if preserveSchedule {
		// The refusal remains durable even if another worker took over,
		// but that worker retains its current schedule.
		nextPoll = current.NextReconciliationAt
	}

	_, err = q.Advance(
		ctx,
		current.ID,
		current.Version,
		model.ReconcilingRepaymentBatchStatus,
		nil,
		0,
		nextPoll,
		reason,
		uc.now(),
		false,
	)
	return err
}
