package contractuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type pointFinancialConfirmationReader interface {
	ReadPointFinancialConfirmationByContract(context.Context, repo.Conn, model.ContractID) (model.PointCheckoutFinancialConfirmation, error)
}

// pointEntitlementDestination reads durable permission to run the financial
// command. Recovery must not fetch a fresh destination or require a currently
// active Point after the immutable claim has been accepted.
func (uc *UseCase) pointEntitlementDestination(
	ctx context.Context,
	conn repo.Conn,
	contract model.Contract,
) (*model.SettlementDestinationReference, error) {
	reader, ok := uc.checkoutSession.(pointFinancialConfirmationReader)
	if !ok {
		return nil, pointCheckoutFinancialAdmissionUnavailable()
	}

	claim, err := reader.ReadPointFinancialConfirmationByContract(ctx, conn, contract.ID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return nil, pointCheckoutFinancialAdmissionUnavailable()
		}

		return nil, err
	}

	if !pointConfirmationMatchesContract(claim, contract) {
		return nil, pointCheckoutFinancialAdmissionUnavailable()
	}

	return &claim.Destination, nil
}

func pointConfirmationMatchesContract(claim model.PointCheckoutFinancialConfirmation, contract model.Contract) bool {
	return contract.PointCheckoutSessionID != nil &&
		claim.Source.SessionID == *contract.PointCheckoutSessionID &&
		claim.ContractID == contract.ID &&
		claim.DecisionID == contract.DecisionID &&
		claim.Source.CustomerID == contract.CustomerID &&
		claim.Source.MerchantProfileID == contract.MerchantProfileID &&
		claim.ActivationRevision > 0 &&
		!claim.ClaimedAt.IsZero() &&
		claim.Destination.IsValid()
}
