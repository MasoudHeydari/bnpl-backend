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

	read := func(ctx context.Context, tx repo.Tx) (bool, error) {
		if uc.paymentAttempt == nil {
			return true, cerr.ServiceUnavailable(fmt.Errorf("%s: checkout attempt repository required", op))
		}
		paymentAttemptQ := uc.paymentAttempt.Tx(tx)
		positive, err := paymentAttemptQ.HasCheckoutPositiveEvidence(ctx, attemptID)
		if err != nil || positive {
			return true, err
		}
		rows, err := uc.financialExecutions.ListCheckoutSepAdmissionExecutions(ctx, tx, attemptID)
		if err != nil {
			return true, err
		}
		for _, row := range rows {
			allowed, err := commandreceipt.CheckoutSepAdmissionAllowsAnotherExplicitCommand(row)
			if err != nil {
				return true, err
			}
			if !allowed {
				return true, nil
			}
		}
		return false, nil
	}
	if tx != nil {
		return read(ctx, tx)
	}

	blocked := true
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			blocked, err = read(ctx, tx)
			return err
		})
	})
	return blocked, err
}

// CheckoutSepPredecessorIsSEP reads the immutable command's provider, not a
// nullable attempt projection or the current configuration. A replacement
// reads its original authorized journal command through the same decoder used
// by recovery. This observation never grants a new admission.
func (uc *UseCase) CheckoutSepPredecessorIsSEP(ctx context.Context, contract model.Contract, attempt model.PaymentAttempt) (bool, error) {
	if attempt.ReplacementSepAdmissionCommandID == nil && len(attempt.FinancialSessionCreateRequest) == 0 {
		return false, nil
	}

	request, err := uc.checkoutSepPredecessorCommand(ctx, contract, attempt)
	if err != nil {
		return false, err
	}

	return request.ProviderCodeFrozen && request.ProviderCode == "sep", nil
}
