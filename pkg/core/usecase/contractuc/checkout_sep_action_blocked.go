package contractuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CheckoutSepActionBlocked is a read-only projection of the existing command
// journal. An admitted or indeterminate predecessor cannot be presented as an
// ordinary payable action, even before the local close transaction commits.
// Explicitly refused operations never prove a bank outcome.
// A caller that already holds the checkout/attempt locks passes its transaction.
func (uc *UseCase) CheckoutSepActionBlocked(ctx context.Context, tx repo.Tx, attemptID model.PaymentAttemptID) (bool, error) {
	const op = "contractuc.UseCase.CheckoutSepActionBlocked"
	if uc.financialExecutions == nil || attemptID.IsZero() {
		return true, cerr.ServiceUnavailable(fmt.Errorf("%s: exact journal identity required", op))
	}

	if uc.paymentAttempt == nil {
		return true, cerr.ServiceUnavailable(fmt.Errorf("%s: checkout attempt repository required", op))
	}

	if tx != nil {
		paymentAttemptQ := uc.paymentAttempt.Tx(tx)
		positive, err := paymentAttemptQ.HasCheckoutPositiveEvidence(ctx, attemptID)
		if err != nil || positive {
			return true, err
		}
		rows, err := uc.financialExecutions.ListCheckoutSepAdmissionExecutions(ctx, tx, attemptID)
		return checkoutSepJournalBlocksAction(rows, err)
	}

	// This is an observation, not a dispatch authorization. The previous
	// read-committed transaction did not lock either row and each statement
	// observed committed state independently. Keep both evidence reads on
	// the same connection without BEGIN/COMMIT. Mutating paths still hold
	// the caller's exact attempt fence and repeat the authoritative checks.
	blocked := true
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		paymentAttemptQ := uc.paymentAttempt.Conn(conn)
		positive, err := paymentAttemptQ.HasCheckoutPositiveEvidence(ctx, attemptID)
		if err != nil || positive {
			return err
		}
		rows, err := uc.financialExecutions.ReadCheckoutSepAdmissionExecutions(ctx, conn, attemptID)
		blocked, err = checkoutSepJournalBlocksAction(rows, err)
		return err
	})
	return blocked, err
}

func checkoutSepJournalBlocksAction(rows []repo.FinancialCommandExecution, err error) (bool, error) {
	if err != nil {
		return true, err
	}
	for _, row := range rows {
		allowed, err := commandreceipt.CheckoutSepAdmissionAllowsAnotherExplicitCommand(row)
		if err != nil || !allowed {
			return true, err
		}
	}
	return false, nil
}
