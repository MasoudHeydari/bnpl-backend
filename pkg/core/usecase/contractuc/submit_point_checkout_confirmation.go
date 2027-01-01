package contractuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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
			decisionQ := uc.decision.Tx(tx)
			requiresPayment, err := uc.contractRequiresInitialPaymentInTx(ctx, decisionQ, contract, tx)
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
