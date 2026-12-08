package customercredituc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// lockCreditOwnerForAssignment serializes grant decisions of two accounts with
// one legal owner. A missing or mismatched owner is an identity conflict, never
// an opportunity to skip the lock.
func (uc *UseCase) lockCreditOwnerForAssignment(
	ctx context.Context,
	tx repo.Tx,
	profile model.CustomerProfile,
) error {
	const op = "customercredituc.UseCase.lockCreditOwnerForAssignment"
	if profile.CreditOwnerID.IsZero() {
		return cerr.InternalError(fmt.Errorf("%s: legal-person identity is missing", op))
	}

	sharedCreditQ := uc.sharedCredit.Tx(tx)
	ownerID, err := sharedCreditQ.LockOwnerByCustomer(ctx, profile.ID)
	if err != nil {
		return fmt.Errorf("%s: lock owner: %w", op, err)
	}

	if ownerID != profile.CreditOwnerID {
		return cerr.Conflict(fmt.Errorf("%s: customer identity disagrees with the locked legal person", op))
	}

	return nil
}

// enrollExistingSharedCredit is exclusively used by authenticated credit
// initiation. It grants only per-account access and cannot increase the shared
// limit; GET and merchant Checkout never call it. The caller holds the
// allocation configuration and credit-owner fences through this transaction;
// strategy is the effective allocation rule resolved under those fences.
func (uc *UseCase) enrollExistingSharedCredit(
	ctx context.Context,
	tx repo.Tx,
	profile model.CustomerProfile,
	currency model.Currency,
	kind model.CreditKind,
	now time.Time,
	strategy model.CreditAllocationStrategy,
) (*AssignInitialLimitOutput, error) {
	const op = "customercredituc.UseCase.enrollExistingSharedCredit"
	if profile.CreditOwnerID.IsZero() {
		return nil, cerr.InternalError(fmt.Errorf("%s: legal-person identity is missing", op))
	}

	// Scope guard: shared credit may only be reused while the owner may
	// purchase in its current credit scope. A pending, suspended, or
	// terminating organizational membership must not grow access to credit
	// through another customer profile of the same legal person.
	allowed, reason, err := uc.purchaseGate.PurchaseAllowed(ctx, tx, profile.CreditOwnerID)
	if err != nil {
		return nil, fmt.Errorf("%s: purchase gate: %w", op, err)
	}

	if !allowed {
		return nil, purchasegate.NewBlockedError(reason)
	}

	if strategy == model.DenyCreditAllocationStrategy {
		// An explicit denial only permits returning already usable credit for
		// this exact enrolled profile in the current scope. No enrollment
		// write is attempted, not even an idempotent INSERT.
		accountQ := uc.creditAccount.Tx(tx)
		account, err := accountQ.LockByCustomerIDCurrencyAndKind(ctx, profile.ID, currency, kind)
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return nil, nil
		}

		if err != nil {
			return nil, fmt.Errorf("%s: load enrolled credit: %w", op, err)
		}

		if account.CreditOwnerID != profile.CreditOwnerID {
			return nil, cerr.InternalError(fmt.Errorf("%s: enrolled account owner mismatch", op))
		}

		if !account.IsUsableAt(now) {
			return nil, nil
		}

		return uc.existingSharedCreditOutput(ctx, tx, profile.ID, account)
	}

	sharedCreditQ := uc.sharedCredit.Tx(tx)
	account, err := sharedCreditQ.LockByOwnerAndKind(
		ctx,
		profile.CreditOwnerID,
		currency,
		kind,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return nil, nil
		}

		return nil, fmt.Errorf("%s: load person credit: %w", op, err)
	}

	if !account.IsUsableAt(now) {
		// Another account cannot renew an expired or revoked person's grant.
		if account.CustomerID != profile.ID {
			return nil, cerr.Conflict(fmt.Errorf("%s: legal person already has non-usable credit", op))
		}

		return nil, nil
	}

	_, err = sharedCreditQ.EnrollCustomer(
		ctx,
		profile.ID,
		account.ID,
		profile.CreditOwnerID,
		now,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: enroll account: %w", op, err)
	}

	return uc.existingSharedCreditOutput(ctx, tx, profile.ID, account)
}

func (uc *UseCase) existingSharedCreditOutput(
	ctx context.Context,
	tx repo.Tx,
	customerID model.CustomerID,
	account model.CreditAccount,
) (*AssignInitialLimitOutput, error) {
	decisionQ := uc.decision.Tx(tx)
	output, err := uc.outputFromExistingCreditAccount(ctx, decisionQ, account)
	if err != nil {
		return nil, err
	}

	output.Result = AssignInitialLimitResultAlreadyAssigned
	// Another account may reuse person-level capacity, not the originating
	// account's credit assessment explanations or private decision reasons.
	if account.CustomerID != customerID {
		output.Decision.ReasonCodes = nil
	}

	if output.CreditLimit != nil {
		output.CreditLimit.CustomerID = customerID
	}

	return &output, nil
}
