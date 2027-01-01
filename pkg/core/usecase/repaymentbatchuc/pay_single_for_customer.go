package repaymentbatchuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PaySingleForCustomer delegates to the single immutable Create operation.
func (uc *UseCase) PaySingleForCustomer(ctx context.Context, subject model.ExternalSubjectID,
	contractID model.ContractID, installmentID model.InstallmentID, channel model.PaymentChannel,
	key, provider string, urls extcollection.ReturnURLs,
) (CustomerPaymentObservation, error) {
	if provider == "" || !urls.IsComplete() {
		return CustomerPaymentObservation{}, cerr.InternalError(fmt.Errorf("repayment provider/return URL are not configured"))
	}
	row, err := uc.CreateSingleForCustomer(ctx, subject, contractID, installmentID, channel, key, provider, urls)
	if err != nil {
		return CustomerPaymentObservation{}, err
	}
	return uc.GetForCustomer(ctx, subject, row.ID)
}
