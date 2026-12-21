package contractuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type pointFinancialConfirmationWriter interface {
	ClaimPointFinancialConfirmation(context.Context, repo.Tx, model.PointCheckoutFinancialConfirmation) (model.PointCheckoutFinancialConfirmation, error)
}

// PreparePointCheckoutForConfirmation freezes the first contract and claims
// financial confirmation in one transaction. The caller must pass the
// activation revision from the exact published link and the stable buyer
// command. No external financial call is made here; historical recovery
// uses the committed claim, without re-running this first-purchase review.
func (uc *UseCase) PreparePointCheckoutForConfirmation(
	ctx context.Context,
	sources PointContractPreparationSources,
	input PointContractReviewInput,
	activationRevision int64,
	commandID uuid.UUID,
) (CreateContractOutput, error) {
	const op = "contractuc.UseCase.PreparePointCheckoutForConfirmation"

	if activationRevision <= 0 || commandID == uuid.Nil {
		return CreateContractOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: exact publication revision and command are required", op))
	}

	writer, ok := uc.checkoutSession.(pointFinancialConfirmationWriter)
	if !ok {
		return CreateContractOutput{}, pointCheckoutFinancialAdmissionUnavailable()
	}

	return uc.preparePointCheckoutContract(ctx, sources, input, func(ctx context.Context, tx repo.Tx, prepared CreateContractOutput) error {
		pointQ, ok := uc.checkoutSession.Tx(tx).(repo.CheckoutSessionPointTxQueryer)
		if !ok {
			return pointCheckoutFinancialAdmissionUnavailable()
		}

		binding, err := pointQ.ReadPointCheckoutCommitment(ctx, input.Checkout)
		if err != nil {
			return err
		}

		destination := binding.SettlementDestination()
		if binding.ContractID == nil || *binding.ContractID != prepared.Contract.ID ||
			binding.DecisionID == nil || *binding.DecisionID != input.DecisionID || !destination.IsValid() {
			return cerr.InternalError(fmt.Errorf("%s: persisted checkout does not match financial confirmation", op))
		}

		_, err = writer.ClaimPointFinancialConfirmation(ctx, tx, model.PointCheckoutFinancialConfirmation{
			Source:             input.Checkout,
			BuyerSubjectID:     input.Subject,
			ActivationRevision: activationRevision,
			DecisionID:         input.DecisionID,
			ContractID:         prepared.Contract.ID,
			Destination:        destination,
			CommandID:          commandID,
		})

		return err
	})
}
