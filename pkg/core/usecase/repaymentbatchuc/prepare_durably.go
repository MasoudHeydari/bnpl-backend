package repaymentbatchuc

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PrepareDurably persists an immutable customer-accepted assessment plus
// installment claims before calling FC. A lost FC response can be recovered
// with GetBySource; no second source identity is ever minted for a retry.
func (uc *UseCase) PrepareDurably(ctx context.Context, plan collectionpayment.Plan, key string) (extcollection.Result, error) {
	if err := plan.Validate(); err != nil {
		return extcollection.Result{}, err
	}

	if err := extcollection.ValidateFinancialCoreCollectionPayer(plan.Payer); err != nil {
		if errors.Is(err, extcollection.ErrBusinessPartnerPayerNotSupported) {
			return extcollection.Result{}, businessPartnerPayerNotSupportedError(err)
		}

		return extcollection.Result{}, err
	}

	if key == "" || len(key) > 256 {
		return extcollection.Result{}, cerr.InvalidArgument(fmt.Errorf("invalid repayment idempotency key"))
	}

	payload, err := plan.CanonicalSnapshot()
	if err != nil {
		return extcollection.Result{}, err
	}

	now := uc.now()
	row := repo.RepaymentBatchRow{
		ID: plan.ID, CustomerID: plan.CustomerID, ExternalCustomerID: plan.ExternalCustomerID,
		IdempotencyKey: key, Snapshot: payload, Currency: plan.Currency,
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
				if existing.ID != plan.ID || !bytes.Equal(canonical, payload) {
					return cerr.Conflict(fmt.Errorf("repayment idempotency key reused with different snapshot"))
				}

				row = existing
				return nil
			}

			if !cerr.IsCode(getErr, cerr.CodeResourceNotFound) {
				return getErr
			}

			if err := plan.ValidateNewPaymentLimits(); err != nil {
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

	// Existing state may have an FC identity. Read it, never prepare another
	// logical batch. The original source identity is immutable.
	if row.FinancialCollectionPaymentID != nil &&
		*row.FinancialCollectionPaymentID != "" {
		result, err := uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
		if err != nil {
			return extcollection.Result{}, err
		}

		if _, err := uc.observeStatus(ctx, row, result); err != nil {
			return extcollection.Result{}, err
		}

		return result, nil
	}

	if prepareNeedsExplicitRetry(row.LastReasonCode) {
		return extcollection.Result{}, prepareReviewError()
	}

	// Prepare itself is FC-idempotent for the immutable source and key. Calling
	// it again after an unknown outcome cannot create a second collection.
	result, err := uc.executePrepare(ctx, row, plan, nil)
	if err != nil {
		return extcollection.Result{}, err
	}

	if _, err := uc.validateAndBindSnapshot(ctx, row, result); err != nil {
		cause := prepareAcceptanceFailure(err)
		return extcollection.Result{}, errors.Join(err, uc.recordPrepareFailure(ctx, row, cause, nil))
	}

	// Preparing may race an earlier error path that scheduled reconciliation.
	// Re-read the local version fence rather than reporting a false conflict
	// after FC already accepted the immutable snapshot.
	latest, err := uc.load(ctx, row.ID)
	if err != nil {
		return extcollection.Result{}, err
	}

	if latest.StartIdempotencyKey != nil || latest.Status.IsTerminal() {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("collection Start was already recorded while Prepare was in flight"))
	}

	if latest.Status == model.PreparedRepaymentBatchStatus {
		return result, nil
	}

	if err := uc.persistReconciliationTransition(
		ctx,
		latest,
		model.PreparedRepaymentBatchStatus,
		&result.CollectionPaymentID,
		result.SnapshotRevision,
		latest.SnapshotExpiresAt,
		nil,
		nil,
		true,
	); err != nil {
		return extcollection.Result{}, err
	}
	return result, nil
}

// Only invalid immutable evidence proves a deterministic acceptance conflict.
// A database timeout or transaction conflict after a remote response is an
// ambiguous local persistence failure and must remain eligible for lookup.
func prepareAcceptanceFailure(err error) error {
	if errors.Is(err, errReconciliationEvidenceConflict) {
		return extcheckout.NewFailure(extcheckout.FailureClassPermanentConflict, err)
	}

	return err
}

// A write rejection must be durable before a worker may consider resending the
// same immutable Prepare. Even a permanent failure proves no monetary outcome;
// continue read-only source lookup and retain the installment claim.
func prepareNeedsExplicitRetry(reason *string) bool {
	return collectionCommandNeedsExplicitRetry("prepare_", reason)
}

func (uc *UseCase) recordPrepareFailure(ctx context.Context, row repo.RepaymentBatchRow, cause error, claim *repo.CollectionReconciliationClaim) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return uc.recordPrepareFailureInTx(
				ctx,
				tx,
				row,
				cause,
				claim != nil,
			)
		})
	})
}

func (uc *UseCase) recordPrepareFailureInTx(
	ctx context.Context,
	tx repo.Tx,
	row repo.RepaymentBatchRow,
	cause error,
	preserveSchedule bool,
) error {
	const op = "repaymentbatchuc.UseCase.recordPrepareFailure"
	reason := collectionCommandFailureReason("prepare_", cause)
	q := uc.batches.Tx(tx)
	current, err := q.LockByID(ctx, row.ID)
	if err != nil {
		return err
	}

	if current.FinancialCollectionPaymentID != nil || current.Status.IsTerminal() {
		// A valid concurrent acceptance outranks any earlier rejection.
		return nil
	}

	if current.IdempotencyKey != row.IdempotencyKey || !bytes.Equal(current.Snapshot, row.Snapshot) {
		return cerr.Conflict(fmt.Errorf("%s: immutable collection identity changed", op))
	}

	if prepareNeedsExplicitRetry(current.LastReasonCode) {
		reason = current.LastReasonCode
	}

	poll := uc.now().Add(defaultReconciliationInterval)
	if prepareNeedsExplicitRetry(reason) {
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
