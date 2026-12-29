package contractuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// retryLinkedCheckoutSEP executes only the explicit linked buyer instruction.
// The caller has authenticated the customer (session ownership or fresh OTP).
// Existing checkout commercial admission remains authoritative for fresh dispatch.
func (uc *UseCase) retryLinkedCheckoutSEP(ctx context.Context, contract model.Contract, command CheckoutBuyerPaymentCommand) (CreateContractOutput, error) {
	const op = "contractuc.UseCase.retryLinkedCheckoutSEP"
	if contract.PointCheckoutSessionID != nil || command.Original || command.ID == uuid.Nil || command.SessionID.IsZero() ||
		command.EvaluationGeneration < 1 || command.AuthenticatedCustomerID.IsZero() || command.SepRetry == nil {
		return CreateContractOutput{}, cerr.Conflict(fmt.Errorf("%s: explicit linked SEP checkout instruction required", op))
	}

	selection := *command.SepRetry
	if err := selection.Validate(); err != nil {
		return CreateContractOutput{}, err
	}

	var buyer model.CustomerProfile
	var predecessor model.PaymentAttempt
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			customerQ := uc.customerProfile.Tx(tx)
			var err error
			buyer, err = customerQ.GetByExternalCustomerID(ctx, command.AuthenticatedCustomerID)
			if err != nil {
				return err
			}

			if buyer.ID != contract.CustomerID {
				return cerr.Conflict(fmt.Errorf("%s: buyer differs from checkout owner", op))
			}

			attemptQ := uc.paymentAttempt.Tx(tx)
			predecessor, err = attemptQ.GetByIDWithItems(ctx, selection.PreviousAttemptID)
			if err != nil {
				return err
			}

			if predecessor.ContractID != contract.ID {
				return cerr.Conflict(fmt.Errorf("%s: attempt belongs to another contract", op))
			}

			return nil
		})
	})
	if err != nil {
		return CreateContractOutput{}, err
	}

	intent, err := commandreceipt.BuildCheckoutSepRetryIntent(buyer, buyer.ExternalSubjectID, predecessor, command.ID, selection)
	if err != nil {
		return CreateContractOutput{}, err
	}

	admission, admissionErr := uc.prepareCheckoutRetryAdmission(ctx, contract)
	gate := func(ctx context.Context, tx repo.Tx, locked model.Contract, attempt model.PaymentAttempt, currentBuyer model.CustomerProfile) error {
		if admissionErr != nil {
			return admissionErr
		}

		if locked.PointCheckoutSessionID != nil || currentBuyer.ExternalCustomerID != command.AuthenticatedCustomerID ||
			(command.ExpectedPredecessor != nil && *command.ExpectedPredecessor != attempt.ID) {
			return cerr.Conflict(fmt.Errorf("%s: checkout retry observation differs", op))
		}

		decisionQ := uc.decision.Tx(tx)
		required, err := uc.contractRequiresInitialPaymentInTx(ctx, decisionQ, locked, tx)
		if err != nil {
			return err
		}

		if !required {
			return cerr.Conflict(fmt.Errorf("%s: checkout does not require initial payment", op))
		}

		sessionQ := uc.checkoutSession.Tx(tx)
		session, err := sessionQ.LockByContractID(ctx, locked.ID)
		if err != nil {
			return err
		}

		if session.ID != command.SessionID || session.EvaluationGeneration != command.EvaluationGeneration || session.CustomerID == nil ||
			*session.CustomerID != locked.CustomerID || session.DecisionID == nil || *session.DecisionID != locked.DecisionID ||
			(session.Status != model.OpenCheckoutSessionStatus && session.Status != model.ProcessingCheckoutSessionStatus) ||
			(session.ConfirmationAttemptID != nil && session.ConfirmationAttemptID.UUID() == command.ID) {
			return cerr.Conflict(fmt.Errorf("%s: linked checkout no longer authorizes this retry", op))
		}

		return uc.validateCheckoutRetryAdmission(ctx, tx, locked, admission)
	}

	return uc.executeCheckoutSepRetry(ctx, intent, gate)
}
