package repaymentbatchuc

import (
	"context"
	"github.com/google/uuid"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// RetryPaymentForCustomer selects the original durable return destinations;
// configuration changes must not reinterpret a previously accepted payment.
func (uc *UseCase) RetryPaymentForCustomer(ctx context.Context, subject model.ExternalSubjectID, id uuid.UUID, key string, selection SepRetrySelection) (extcollection.Result, error) {
	row, err := uc.RequireCustomerBatch(ctx, subject, id)
	if err != nil {
		return extcollection.Result{}, err
	}
	command, err := createCommandFromRow(row)
	if err != nil {
		return extcollection.Result{}, err
	}
	return uc.RetryForCustomer(ctx, subject, id, key, selection, command.URLs)
}
