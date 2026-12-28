package repaymentbatchuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RequireCustomerBatch resolves the trusted Identity subject to the BNPL
// customer profile before revealing any batch or Financial Core payment data.
func (uc *UseCase) RequireCustomerBatch(
	ctx context.Context, subject model.ExternalSubjectID, id uuid.UUID,
) (repo.RepaymentBatchRow, error) {
	if subject.IsZero() || id == uuid.Nil {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("customer and batch ids are required"))
	}

	var row repo.RepaymentBatchRow
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		customerQ := uc.customer.Conn(conn)
		batchesQ := uc.batches.Conn(conn)

		profile, err := customerQ.GetByExternalSubjectID(ctx, subject)
		if err != nil {
			return err
		}

		row, err = batchesQ.GetByID(ctx, id)
		if err != nil {
			return err
		}

		if row.CustomerID != profile.ID || row.ExternalCustomerID != profile.ExternalCustomerID {
			return cerr.ResourceNotFound(fmt.Errorf("repayment batch not found for authenticated customer"))
		}

		return nil
	})
	return row, err
}
