package repaymentbatchuc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

	// Include ALL FC first-start bound settings in this durable fingerprint.
	// A different key cannot buy a second provider attempt after an unknown
	// outcome or a lost response.
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s|%d|%s",
		key, providerCode, urls.Success, urls.Failure, urls.Cancel,
		row.SnapshotRevision, *row.FinancialCollectionPaymentID)))
	fingerprint := "sha256:" + hex.EncodeToString(digest[:])

	if row.Status != model.PreparedRepaymentBatchStatus && row.Status != model.StartingRepaymentBatchStatus {
		// Query an existing in-flight attempt; never issue a new START.
		result, err := uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
		if err != nil {
			return extcollection.Result{}, err
		}

		if err := validateCollectionSnapshotIdentity(row, result); err != nil {
			return extcollection.Result{}, err
		}

		return result, nil
	}

	// Record the immutable Start parameters BEFORE crossing the network.
	// Locking and CAS also serialize two concurrent API Start commands.
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			batchesQ := uc.batches.Tx(tx)
			var bindErr error
			row, bindErr = batchesQ.BindStart(ctx, id, key, fingerprint, uc.now())
			return bindErr
		})
	})
	if err != nil {
		return extcollection.Result{}, err
	}

	result, err := uc.financial.Start(ctx, *row.FinancialCollectionPaymentID, key, providerCode, urls, row.SnapshotRevision)
	if err != nil {
		uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil)
		return extcollection.Result{}, err
	}

	if err := validateCollectionSnapshotIdentity(row, result); err != nil {
		uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil)
		return extcollection.Result{}, err
	}

	uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil)
	return result, nil
}
