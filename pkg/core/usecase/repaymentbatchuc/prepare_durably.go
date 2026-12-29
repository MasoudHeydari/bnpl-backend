package repaymentbatchuc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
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

	payload, err := json.Marshal(plan)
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
				canonical, encodeErr := json.Marshal(prior)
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

			var createErr error
			row, createErr = q.Create(ctx, row, ids)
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

		if _, err := uc.validateAndBindSnapshot(ctx, row, result); err != nil {
			return extcollection.Result{}, err
		}

		return result, nil
	}

	// Prepare itself is FC-idempotent for the immutable source and key. Calling
	// it again after an unknown outcome cannot create a second collection.
	result, err := uc.financial.Prepare(ctx, plan, key)
	if err != nil {
		uc.scheduleReconciliation(ctx, row, nil, 0, nil)
		return extcollection.Result{}, err
	}

	if _, err := uc.validateAndBindSnapshot(ctx, row, result); err != nil {
		uc.scheduleReconciliation(ctx, row, nil, 0, nil)
		return extcollection.Result{}, err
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

	if err := uc.persistTransition(ctx, latest, model.PreparedRepaymentBatchStatus,
		&result.CollectionPaymentID, result.SnapshotRevision, latest.SnapshotExpiresAt, nil); err != nil {
		return extcollection.Result{}, err
	}
	return result, nil
}
