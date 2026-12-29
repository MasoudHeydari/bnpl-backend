package repaymentbatchuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ReleaseForCustomer retires a never-bound accepted snapshot using FC's
// atomic release operation; it cannot cancel an existing provider intent.
func (uc *UseCase) ReleaseForCustomer(ctx context.Context, subject model.ExternalSubjectID, id uuid.UUID) (repo.RepaymentBatchRow, error) {
	row, err := uc.RequireCustomerBatch(ctx, subject, id)
	if err != nil {
		return repo.RepaymentBatchRow{}, err
	}
	if row.Status == model.ReleasedRepaymentBatchStatus {
		return row, nil
	}
	if row.Status.IsTerminal() || row.FinancialCollectionPaymentID == nil {
		return row, cerr.Conflict(fmt.Errorf("collection cannot be released"))
	}
	result, err := uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
	if err != nil {
		return row, err
	}
	row, err = uc.validateAndBindSnapshot(ctx, row, result)
	if err != nil {
		return row, err
	}
	if result.Status == extcollection.Released {
		if err := uc.recordReleased(ctx, row, result); err != nil {
			return row, err
		}
	} else if _, err := uc.releaseUnstarted(ctx, row, result); err != nil {
		return row, err
	}
	return uc.load(ctx, row.ID)
}
