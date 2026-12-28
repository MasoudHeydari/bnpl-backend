package repaymentbatchuc

import (
	"context"

	"github.com/google/uuid"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// StartForCustomer protects the state-changing RPC behind a trusted subject
// mapping. API clients cannot start an arbitrary customer's batch by UUID.
func (uc *UseCase) StartForCustomer(
	ctx context.Context, subject model.ExternalSubjectID, id uuid.UUID,
	key, provider string, urls extcollection.ReturnURLs,
) (extcollection.Result, error) {
	if _, err := uc.RequireCustomerBatch(ctx, subject, id); err != nil {
		return extcollection.Result{}, err
	}

	return uc.StartPayment(ctx, id, key, provider, urls)
}
