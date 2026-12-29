package contractuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RetryPointCheckoutSEP binds the buyer's affirmative disclosure to the exact
// persisted predecessor. The authenticated subject comes from the existing
// Point confirmation, not the transport payload.
func (uc *UseCase) RetryPointCheckoutSEP(ctx context.Context, sources PointContractPreparationSources, claim model.PointCheckoutFinancialConfirmation, command uuid.UUID, selection commandreceipt.CheckoutSepRetrySelection, requireNew func() error) (CreateContractOutput, error) {
	const op = "contractuc.UseCase.RetryPointCheckoutSEP"
	if command == uuid.Nil || command == claim.CommandID || selection.PreviousAttemptID.IsZero() {
		return CreateContractOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: distinct explicit SEP retry command required", op))
	}

	var buyer model.CustomerProfile
	var predecessor model.PaymentAttempt
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			customerQ := uc.customerProfile.Tx(tx)
			var err error
			buyer, err = customerQ.GetByExternalSubjectID(ctx, claim.BuyerSubjectID)
			if err != nil {
				return err
			}
			if buyer.ID != claim.Source.CustomerID {
				return extcustomer.VerifiedEvidenceRequired()
			}
			attemptQ := uc.paymentAttempt.Tx(tx)
			predecessor, err = attemptQ.GetByIDWithItems(ctx, selection.PreviousAttemptID)
			if err != nil {
				return err
			}
			if predecessor.ContractID != claim.ContractID {
				return cerr.Conflict(fmt.Errorf("%s: attempt belongs to another contract", op))
			}
			return nil
		})
	})
	if err != nil {
		return CreateContractOutput{}, err
	}

	intent, err := commandreceipt.BuildCheckoutSepRetryIntent(buyer, claim.BuyerSubjectID, predecessor, command, selection)
	if err != nil {
		return CreateContractOutput{}, err
	}

	// Fresh reads happen outside the write transaction. A transient dependency
	// failure only denies a new command; it cannot invalidate an exact prior
	// dispatch. The locked gate reuses all existing Point retry checks.
	admission, admissionErr := uc.preparePointRetryAdmission(ctx, sources, claim, requireNew)
	gate := func(ctx context.Context, tx repo.Tx, contract model.Contract, _ model.PaymentAttempt, currentBuyer model.CustomerProfile) error {
		if admissionErr != nil {
			return admissionErr
		}
		if !currentBuyer.IsActive() || currentBuyer.ExternalSubjectID != claim.BuyerSubjectID || currentBuyer.ExternalCustomerID != admission.buyer.ExternalCustomerID || currentBuyer.CreditOwnerID != admission.buyer.CreditOwnerID {
			return extcustomer.VerifiedEvidenceRequired()
		}
		if !pointConfirmationMatchesContract(claim, contract) || currentBuyer.CreditOwnerID != contract.CreditOwnerID {
			return pointCheckoutFinancialAdmissionUnavailable()
		}
		decisionQ := uc.decision.Tx(tx)
		required, err := uc.contractRequiresInitialPaymentInTx(ctx, decisionQ, contract, tx)
		if err != nil {
			return err
		}
		if !required {
			return pointCheckoutFinancialAdmissionUnavailable()
		}
		return uc.validatePointRetryAdmission(ctx, tx, sources, claim, contract, admission, true)
	}
	return uc.executeCheckoutSepRetry(ctx, intent, gate)
}
