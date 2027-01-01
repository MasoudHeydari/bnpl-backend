package contractuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/businessrule"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// lockCheckoutCreditAccount selects the independently governed account named
// by the Decision's immutable policy. A monthly checkout must never consume
// installment capacity or vice versa; no amount is reserved by this lock.
func lockCheckoutCreditAccount(
	ctx context.Context,
	q repo.CreditAccountProductTxQueryer,
	customerID model.CustomerID,
	currency model.Currency,
	kind model.CreditKind,
) (model.CreditAccount, error) {
	const op = "contractuc.lockCheckoutCreditAccount"

	var (
		account model.CreditAccount
		err     error
	)
	switch kind {
	case model.PayInInstallmentsCreditKind:
		account, err = q.LockByCustomerIDAndCurrency(ctx, customerID, currency)

	case model.PayNextMonthCreditKind:
		account, err = q.LockByCustomerIDCurrencyAndKind(ctx, customerID, currency, kind)

	default:
		return model.CreditAccount{}, cerr.InternalError(fmt.Errorf("%s: unsupported frozen checkout credit kind %q", op, kind))
	}

	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.CreditAccount{}, creditAccountNotUsableForContractError()
	}

	return account, err
}

// validateFinalCheckoutCredit rechecks the frozen rule against the current
// selected account inside the first-Contract transaction, after the account
// lock. It does not change the principal that activation will consume.
// ValidateCheckoutReplacementCredit checks the current credit snapshot for an
// unseen replacement command. A caller may use an ordinary transactional read
// to reject before consuming OTP, but financial admission must re-read under
// the existing owner/account locks before authorizing a replacement attempt.
func ValidateCheckoutReplacementCredit(
	ctx context.Context,
	q repo.CreditAccountProductQueryer,
	allocation model.CheckoutDecisionAllocation,
	account model.CreditAccount,
	contract model.Contract,
	now time.Time,
) error {
	if account.CreditOwnerID != contract.CreditOwnerID || account.Currency != contract.Currency || account.CreditKind != contract.CreditKind {
		return creditAccountNotUsableForContractError()
	}

	return validateFinalCheckoutCredit(ctx, q, allocation, account, contract.CreditKind, now)
}

func validateFinalCheckoutCredit(
	ctx context.Context,
	q repo.CreditAccountProductQueryer,
	allocation model.CheckoutDecisionAllocation,
	account model.CreditAccount,
	policyKind model.CreditKind,
	now time.Time,
) error {
	const op = "contractuc.validateFinalCheckoutCredit"

	if !allocation.ExpiresAt.After(now) {
		return checkoutDecisionAllocationExpiredError()
	}

	kind := model.EffectiveCreditKind(policyKind)
	if !allocation.CreditKind.IsValid() || allocation.CreditKind != kind {
		return cerr.InternalError(fmt.Errorf("%s: frozen credit product does not match checkout policy", op))
	}

	rule, err := businessrule.Resolve(allocation.BusinessRuleID, allocation.BusinessRuleVersion)
	if err != nil {
		return cerr.InternalError(fmt.Errorf("%s: resolve frozen checkout business rule: %w", op, err))
	}

	// The other historical catalog rules cannot authorize new commitments
	// in the launch scope. Existing Contracts replay above this boundary.
	if !rule.ActiveAtBuild {
		return cerr.InternalError(fmt.Errorf("%s: frozen checkout business rule does not permit new launch purchases", op))
	}

	if rule.Shortfall != businessrule.RejectShortfall ||
		allocation.ApprovedFinancedAmountMinor != allocation.RequestedAmountMinor ||
		allocation.UpfrontAmountMinor != 0 {
		return cerr.InternalError(fmt.Errorf("%s: frozen checkout allocation violates full financing", op))
	}

	if !account.IsUsableAt(now) {
		return creditAccountNotUsableForContractError()
	}

	if account.AvailableAmountMinor() < allocation.RequestedAmountMinor {
		return insufficientCreditForContractError(account.AvailableAmountMinor(), allocation.RequestedAmountMinor)
	}

	if kind == model.PayNextMonthCreditKind {
		blocked, err := purchasegate.PreviousMonthlyCycleUnpaid(ctx, q, allocation.CustomerID, allocation.Currency, now)
		if err != nil {
			return err
		}

		if blocked {
			return monthlyPreviousCycleUnpaidError()
		}
	}

	return nil
}
