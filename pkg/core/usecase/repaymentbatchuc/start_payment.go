package repaymentbatchuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// StartPayment saves STARTING before the remote call. It may be retried only
// with the same FC idempotency key and bound provider settings. An ambiguous
// response is recovered by Get, not by minting another payment attempt.
func (uc *UseCase) StartPayment(ctx context.Context, id uuid.UUID, key, providerCode string, urls extcollection.ReturnURLs) (extcollection.Result, error) {
	if key == "" || len(key) > 256 || providerCode == "" || !urls.IsComplete() {
		return extcollection.Result{}, cerr.InvalidArgument(fmt.Errorf("start payment requires idempotency key, provider and return URLs"))
	}

	row, err := uc.load(ctx, id)
	if err != nil {
		return extcollection.Result{}, err
	}

	if row.Status.IsTerminal() {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("repayment batch is terminal"))
	}

	if row.FinancialCollectionPaymentID == nil || *row.FinancialCollectionPaymentID == "" || row.SnapshotRevision < 1 {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("repayment batch must be prepared in FC first"))
	}

	command := startCommand{
		CollectionID: *row.FinancialCollectionPaymentID, Revision: row.SnapshotRevision,
		Key: key, Provider: providerCode, URLs: urls,
	}
	payload, fingerprint, err := command.encode()
	if err != nil {
		return extcollection.Result{}, cerr.InvalidArgument(err)
	}

	// Reject different requests even in reconciliation, not only STARTING.
	if row.StartIdempotencyKey != nil {
		prior, err := startCommandFromRow(row)
		if err != nil || prior != command {
			return extcollection.Result{}, cerr.Conflict(fmt.Errorf("collection Start conflicts with previously authorized command"))
		}
	}

	if row.SnapshotExpiresAt == nil {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("collection snapshot acceptance missing"))
	}
	expired := !uc.now().Before(*row.SnapshotExpiresAt)
	if expired && row.StartIdempotencyKey == nil {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("collection snapshot expired"))
	}

	if expired || (row.Status != model.PreparedRepaymentBatchStatus && row.Status != model.StartingRepaymentBatchStatus) {
		// Query the existing command before considering any exact explicit retry.
		result, err := uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
		if err != nil {
			return extcollection.Result{}, err
		}

		row, err = uc.observeStatus(ctx, row, result)
		if err != nil {
			return extcollection.Result{}, err
		}

		// Only an explicit exact replay after a confirmed never-bound
		// observation may resume a definitively rejected Start. An expired
		// snapshot or existing provider/accounting evidence is read-only.
		if row.Status.IsTerminal() || row.Status == model.ManualReviewRepaymentBatchStatus {
			result.PaymentLink = ""
			return result, nil
		}
		if expired || row.StartIdempotencyKey == nil || !startNeedsExplicitRetry(row.LastReasonCode) ||
			result.Status != extcollection.Prepared || !collectionNeverBound(result) {
			return uc.customerActionResult(ctx, id, result)
		}
	}

	// Record the immutable Start parameters BEFORE crossing the network.
	// Locking and CAS also serialize two concurrent API Start commands.
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			batchesQ := uc.batches.Tx(tx)
			var bindErr error
			row, bindErr = batchesQ.BindStart(ctx, id, key, fingerprint, payload, uc.now())
			return bindErr
		})
	})
	if err != nil {
		return extcollection.Result{}, err
	}

	result, err := uc.financial.Start(ctx, *row.FinancialCollectionPaymentID, key, providerCode, urls, row.SnapshotRevision)
	if err != nil {
		return extcollection.Result{}, errors.Join(err, uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, startFailureReason(err)))
	}

	row, err = uc.observeStatus(ctx, row, result)
	if err != nil {
		return extcollection.Result{}, errors.Join(err, uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, startFailureReason(err)))
	}

	if row.Status.IsTerminal() || row.Status == model.ManualReviewRepaymentBatchStatus {
		result.PaymentLink = ""
		return result, nil
	}
	if err := uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil); err != nil {
		result.PaymentLink = ""
		return result, err
	}

	return uc.customerActionResult(ctx, id, result)
}
