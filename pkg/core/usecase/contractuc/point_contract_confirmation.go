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

	return uc.preparePointCheckoutContract(
		ctx,
		sources,
		input,
		activationRevision,
		func(ctx context.Context, tx repo.Tx, prepared CreateContractOutput) error {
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
		},
	)
}

// SubmitPointCheckoutConfirmation reloads the committed contract and attempt
// before invoking the existing financial fulfillment. A new destination is
// never selected on replay.
func (uc *UseCase) SubmitPointCheckoutConfirmation(
	ctx context.Context,
	claim model.PointCheckoutFinancialConfirmation,
) (CreateContractOutput, error) {
	var prepared CreateContractOutput
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractsQ := uc.contract.Tx(tx)
			contract, err := contractsQ.GetByID(ctx, claim.ContractID)
			if err != nil {
				return err
			}

			if !pointConfirmationMatchesContract(claim, contract) {
				return pointCheckoutFinancialAdmissionUnavailable()
			}

			// Contract.GetByID deliberately omits customer-facing plan
			// projections. Use the immutable Decision/plan activation mode,
			// just as SubmitPreparedCheckoutFulfillment does.
			requiresPayment, err := uc.contractRequiresInitialPaymentInTx(ctx, uc.decision.Tx(tx), contract, tx)
			if err != nil {
				return err
			}
			prepared = CreateContractOutput{
				Result: CreateContractResultAlreadyExists, Contract: contract,
				PaymentRequired: requiresPayment,
			}
			if prepared.PaymentRequired && contract.Status == model.PaymentPendingContractStatus {
				attemptQ := uc.paymentAttempt.Tx(tx)
				prepared.PaymentAttempt, err = readPointCommandAttempt(ctx, attemptQ, contract.ID, checkoutPaymentIdempotencyKey(contract.ID))
			}

			return err
		})
	})
	if err != nil {
		return CreateContractOutput{}, err
	}

	if prepared.PaymentRequired {
		return uc.submitPointRetry(ctx, prepared)
	}

	// A recognized merchant-funded purchase is historical, not a new
	// entitlement instruction. Unrecognized funding keeps its recovery path.
	if prepared.Contract.Status != model.PaymentPendingContractStatus &&
		(prepared.Contract.Status != model.ActiveContractStatus || contractHasFinancialRecognition(prepared.Contract)) {
		return prepared, nil
	}

	return uc.SubmitPreparedCheckoutFulfillment(ctx, prepared)
}
