package repaymentbatchuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// RetryInitialForCustomer requests recovery of the same authorized Create.
// A different key cannot authorize another collection or new provider settings.
// NotFound permits only exact idempotent replay, never release or a new payment.
func (uc *UseCase) RetryInitialForCustomer(ctx context.Context, subject model.ExternalSubjectID, id uuid.UUID, key string) (extcollection.Result, error) {
	row, err := uc.RequireCustomerBatch(ctx, subject, id)
	if err != nil {
		return extcollection.Result{}, err
	}
	if key == "" || key != row.IdempotencyKey {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("retry must reference the initial collection command key"))
	}
	if row.FinancialCollectionPaymentID != nil || row.Status.IsTerminal() {
		result, err := uc.Reconcile(ctx, id)
		if err != nil {
			return result, err
		}
		return uc.customerActionResult(ctx, id, result)
	}
	plan, err := planFromRow(row)
	if err != nil {
		return extcollection.Result{}, err
	}
	result, err := uc.financial.GetBySource(ctx, id)
	if err != nil {
		if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return extcollection.Result{}, err
		}
		result, err = uc.executeCreate(ctx, row, nil, true)
		if err != nil {
			return extcollection.Result{}, err
		}
	}
	result, err = uc.applyCollectionObservation(ctx, row, plan, result, nil)
	if err != nil {
		return result, err
	}
	return uc.customerActionResult(ctx, id, result)
}
