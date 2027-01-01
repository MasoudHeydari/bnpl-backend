package contractuc

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (uc *UseCase) ensureCheckoutPaymentAttemptInTx(
	ctx context.Context,
	paymentAttemptQ repo.PaymentAttemptTxQueryer,
	input CreateContractInput,
	contractRow model.Contract,
	firstInstallment model.Installment,
	charges []model.InstallmentCharge,
	now time.Time,
) (model.PaymentAttempt, error) {
	const op = "contractuc.UseCase.ensureCheckoutPaymentAttemptInTx"

	existing, err := paymentAttemptQ.GetByContractIDAndPurposeWithItems(
		ctx,
		contractRow.ID,
		model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
	)
	if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.PaymentAttempt{}, err
	}

	returnURL, returnErr := checkoutAttemptReturnURL(uc.paymentReturnURL, contractRow, input.linkSession, existing)
	if returnErr != nil {
		return model.PaymentAttempt{}, returnErr
	}

	retryID := uuid.Nil
	if err == nil {
		if validateErr := validateCheckoutPaymentAttempt(
			existing,
			input,
			contractRow,
			firstInstallment,
			returnURL,
		); validateErr != nil {
			return model.PaymentAttempt{}, validateErr
		}

		if existing.State != model.FailedPaymentAttemptState && existing.State != model.CanceledPaymentAttemptState {
			return existing, nil
		}

		if contractRow.PointCheckoutSessionID != nil {
			return model.PaymentAttempt{}, checkoutPaymentAttemptTerminalStateError(existing.State)
		}

		// Preparation is replay only; only the separately checked payment retry
		// path can authorize a replacement with a new financial identity.
		return existing, nil
	}

	firstCharges := make([]model.InstallmentCharge, 0)
	for _, charge := range charges {
		if charge.InstallmentID == firstInstallment.ID {
			firstCharges = append(firstCharges, charge)
		}
	}

	items, err := model.BuildPaymentAttemptItems(firstInstallment, firstCharges)
	if err != nil {
		return model.PaymentAttempt{}, fmt.Errorf("%s: build checkout payment attempt items: %w", op, err)
	}

	payableAmount, ok := model.PayableAmountFromItems(items)
	if !ok || payableAmount != contractRow.PayableNowAmountMinor {
		return model.PaymentAttempt{}, cerr.InternalError(fmt.Errorf("%s: checkout payment attempt snapshot is inconsistent", op))
	}

	if amountErr := model.ValidatePositiveAmountMinor(payableAmount); amountErr != nil {
		return model.PaymentAttempt{}, cerr.InternalError(fmt.Errorf("%s: checkout payment attempt amount: %w", op, amountErr))
	}

	providerCode := optionalTrimmedString(input.ProviderCode)

	// Financial Core (FC target draft) derives scope from the payment target. Do not require or
	// fabricate TenantID/ContextID for new checkout payment attempts.
	attempt, err := paymentAttemptQ.CreateCheckoutWithItems(
		ctx,
		contractRow.ID,
		firstInstallment.ID,
		contractRow.PayableNowAmountMinor,
		contractRow.Currency,
		model.GatewayPaymentChannel,
		checkoutPaymentIdempotencyKey(contractRow.ID, retryID),
		checkoutPaymentRequestFingerprint(input, contractRow),
		"",
		"",
		providerCode,
		returnURL,
		returnURL,
		returnURL,
		items,
		nil,
		now,
		now,
	)
	if err == nil {
		return attempt, nil
	}

	if !cerr.IsCode(err, cerr.CodeConflict) && !cerr.IsCode(err, cerr.CodeValidationFailed) {
		return model.PaymentAttempt{}, err
	}

	existing, reloadErr := paymentAttemptQ.GetByContractIDAndPurposeWithItems(
		ctx,
		contractRow.ID,
		model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
	)
	if reloadErr != nil {
		return model.PaymentAttempt{}, err
	}

	if validateErr := validateCheckoutPaymentAttempt(
		existing,
		input,
		contractRow,
		firstInstallment,
		returnURL,
	); validateErr != nil {
		return model.PaymentAttempt{}, validateErr
	}

	return existing, nil
}

// checkoutAttemptReturnURL uses the server-built session URL for new Payment
// Link attempts. Historical attempts keep the exact callback accepted by FC.
func checkoutAttemptReturnURL(
	defaultURL string,
	contract model.Contract,
	session model.CheckoutSession,
	existing model.PaymentAttempt,
) (string, error) {
	const op = "contractuc.checkoutAttemptReturnURL"

	if contract.PurchaseChannel != model.PaymentLinkPurchaseChannel {
		return defaultURL, nil
	}

	if !existing.ID.IsZero() {
		frozenURL := strings.TrimSpace(optionalStringValue(existing.SuccessReturnURL))
		if frozenURL == "" {
			return "", cerr.InternalError(fmt.Errorf("%s: existing payment attempt has no frozen return URL", op))
		}

		return frozenURL, nil
	}

	returnURL, err := url.Parse(session.ReturnURL)
	if err != nil || returnURL == nil || returnURL.Host == "" || returnURL.User != nil ||
		(returnURL.Scheme != "https" && returnURL.Scheme != "http") ||
		returnURL.RawQuery != "" || returnURL.ForceQuery || returnURL.Fragment != "" ||
		session.PublicToken.IsZero() ||
		returnURL.EscapedPath() != "/checkout/"+session.PublicToken.String() {
		return "", cerr.InternalError(fmt.Errorf("%s: invalid hosted payment link return destination", op))
	}

	return returnURL.String(), nil
}

// ensureActiveCheckoutPaymentAttempt returns the current non-terminal checkout
// attempt. Replay and recovery never replace a failed attempt: a separate
// admitted buyer command must establish a new durable financial identity.
func (uc *UseCase) ensureActiveCheckoutPaymentAttempt(
	ctx context.Context,
	contractRow model.Contract,
	attempt model.PaymentAttempt,
) (model.PaymentAttempt, error) {
	if attempt.State != model.FailedPaymentAttemptState && attempt.State != model.CanceledPaymentAttemptState {
		return attempt, nil
	}

	// A Point confirmation authorizes its original attempt only. Terminal
	// attempts cannot be replaced by replaying the same buyer command.
	if contractRow.PointCheckoutSessionID != nil {
		return model.PaymentAttempt{}, checkoutPaymentAttemptTerminalStateError(attempt.State)
	}

	now := uc.clock.Now().UTC()
	if !contractRow.AllowsCheckoutPaymentInitiationAt(now) {
		if !contractRow.Status.AllowsCustomerPaymentContinuation() {
			return model.PaymentAttempt{}, contractStateCannotAcceptCheckoutPaymentSessionError(contractRow.Status)
		}

		return model.PaymentAttempt{}, checkoutPaymentSessionExpiredError(
			fmt.Errorf("checkout payment deadline passed at %s",
				contractRow.EffectivePaymentDeadline().UTC().Format(time.RFC3339Nano)),
		)
	}

	if !attempt.FinancialOutcomeResolved {
		return model.PaymentAttempt{}, checkoutPaymentAttemptTerminalStateError(attempt.State)
	}

	// Recovery or replay of a prepared attempt cannot authorize a different
	// buyer instruction, even when its outcome is now definitively failed.
	return model.PaymentAttempt{}, checkoutPaymentAttemptTerminalStateError(attempt.State)
}

// resolveBuyerCheckoutPaymentCommand checks the stored command first. A known
// command always identifies the same immutable attempt, not the latest attempt.
func (uc *UseCase) resolveBuyerCheckoutPaymentCommand(ctx context.Context, prepared CreateContractOutput) (model.PaymentAttempt, error) {
	const op = "contractuc.UseCase.resolveBuyerCheckoutPaymentCommand"
	command := prepared.BuyerPaymentCommand
	contract := prepared.Contract
	latest := prepared.PaymentAttempt
	if contract.PointCheckoutSessionID != nil || command.ID == uuid.Nil || command.SessionID.IsZero() || command.EvaluationGeneration < 1 {
		return model.PaymentAttempt{}, cerr.Conflict(fmt.Errorf("%s: invalid checkout buyer command", op))
	}

	key := checkoutPaymentIdempotencyKey(contract.ID, command.ID)
	if command.Original {
		key = checkoutPaymentIdempotencyKey(contract.ID)
	}

	var known model.PaymentAttempt
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			attemptQ := uc.paymentAttempt.Tx(tx)
			var err error
			known, err = readPointCommandAttempt(ctx, attemptQ, contract.ID, key)
			return err
		})
	})
	if err == nil {
		if !buyerCommandKindMatches(known, command.Original) || known.ReplacementSepAdmissionCommandID != nil {
			return model.PaymentAttempt{}, cerr.Conflict(fmt.Errorf("%s: command kind differs", op))
		}

		return known, nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.PaymentAttempt{}, err
	}

	if command.Original || (command.ExpectedPredecessor != nil && *command.ExpectedPredecessor != latest.ID) ||
		!latest.FinancialOutcomeResolved || (latest.State != model.FailedPaymentAttemptState && latest.State != model.CanceledPaymentAttemptState) ||
		latest.FinancialPositiveObservedAt != nil || latest.FinancialPaidAt != nil || latest.AppliedAt != nil {
		return model.PaymentAttempt{}, cerr.Conflict(fmt.Errorf("%s: explicit retry of the current resolved failed payment is required", op))
	}

	if uc.BeforeTerminalCheckoutPaymentReplacement != nil {
		if err := uc.BeforeTerminalCheckoutPaymentReplacement(ctx); err != nil {
			return model.PaymentAttempt{}, err
		}
	}

	admission, err := uc.prepareCheckoutRetryAdmission(ctx, contract)
	if err != nil {
		return model.PaymentAttempt{}, err
	}

	return uc.replaceTerminalCheckoutPaymentAttempt(ctx, contract, latest, admission, command)
}

// ReadCheckoutBuyerPaymentCommand resolves a buyer command against the
// existing installment, without selecting or authorizing its replacement.
// The caller owns the contract/attempt locks.
func ReadCheckoutBuyerPaymentCommand(
	ctx context.Context,
	q repo.PaymentAttemptTxQueryer,
	current model.PaymentAttempt,
	command CheckoutBuyerPaymentCommand,
) (model.PaymentAttempt, error) {
	key := checkoutPaymentIdempotencyKey(current.ContractID, command.ID)
	if command.Original {
		key = checkoutPaymentIdempotencyKey(current.ContractID)
	}

	if current.IdempotencyKey == key {
		return current, nil
	}

	return q.GetByInstallmentIDAndIdempotencyKeyWithItems(ctx, current.InstallmentID, key)
}

func buyerCommandKindMatches(attempt model.PaymentAttempt, original bool) bool {
	if original {
		return attempt.RetryOfAttemptID == nil
	}

	return attempt.RetryOfAttemptID != nil
}

func (uc *UseCase) replaceTerminalCheckoutPaymentAttempt(
	ctx context.Context,
	contractRow model.Contract,
	attempt model.PaymentAttempt,
	admission checkoutRetryAdmission,
	command CheckoutBuyerPaymentCommand,
) (model.PaymentAttempt, error) {
	const op = "contractuc.UseCase.replaceTerminalCheckoutPaymentAttempt"

	if len(attempt.Items) == 0 {
		return model.PaymentAttempt{}, cerr.InternalError(fmt.Errorf("%s: terminal checkout attempt has no items", op))
	}

	successURL := strings.TrimSpace(optionalStringValue(attempt.SuccessReturnURL))
	failureURL := strings.TrimSpace(optionalStringValue(attempt.FailureReturnURL))
	cancelURL := strings.TrimSpace(optionalStringValue(attempt.CancelReturnURL))
	if successURL == "" || failureURL == "" || cancelURL == "" {
		return model.PaymentAttempt{}, cerr.InternalError(fmt.Errorf("%s: terminal checkout attempt return url is incomplete", op))
	}

	var replaced model.PaymentAttempt
	createdNow := false
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			attemptQ := uc.paymentAttempt.Tx(tx)

			if err := uc.newCreditUsageGuard.LockCreditOwnerForCheckout(ctx, tx, admission.profile.ExternalSubjectID); err != nil {
				return err
			}

			lockedContract, lockErr := contractQ.LockByID(ctx, contractRow.ID)
			if lockErr != nil {
				return lockErr
			}

			// Re-read the domain clock after the row lock: the transaction may have
			// waited past the BNPL payment deadline while blocked on LockByID.
			now := uc.clock.Now().UTC()
			if !lockedContract.AllowsCheckoutPaymentInitiationAt(now) {
				if !lockedContract.Status.AllowsCustomerPaymentContinuation() {
					return contractStateCannotAcceptCheckoutPaymentSessionError(lockedContract.Status)
				}

				return checkoutPaymentSessionExpiredError(
					fmt.Errorf("checkout payment deadline passed at %s",
						lockedContract.EffectivePaymentDeadline().UTC().Format(time.RFC3339Nano)),
				)
			}

			key := checkoutPaymentIdempotencyKey(contractRow.ID, command.ID)
			known, knownErr := readPointCommandAttempt(ctx, attemptQ, lockedContract.ID, key)
			if knownErr == nil {
				if !buyerCommandKindMatches(known, command.Original) || known.ReplacementSepAdmissionCommandID != nil {
					return cerr.Conflict(fmt.Errorf("%s: command kind differs", op))
				}

				replaced = known
				return nil
			}

			if !cerr.IsCode(knownErr, cerr.CodeResourceNotFound) {
				return knownErr
			}

			all, err := attemptQ.LockAllByContractID(ctx, lockedContract.ID)
			if err != nil {
				return err
			}

			if err := requirePointRetryableContract(lockedContract, true, all, now); err != nil {
				return err
			}

			current, currentErr := attemptQ.GetByContractIDAndPurposeWithItems(ctx, lockedContract.ID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose)
			if currentErr != nil {
				return currentErr
			}

			if lockedContract.PointCheckoutSessionID != nil || current.ID != attempt.ID || command.ID == uuid.Nil {
				return cerr.Conflict(fmt.Errorf("%s: retry no longer targets the current failed attempt", op))
			}

			sessionQ := uc.checkoutSession.Tx(tx)
			session, err := sessionQ.LockByContractID(ctx, contractRow.ID)
			if err != nil {
				return err
			}

			if session.ID != command.SessionID || session.EvaluationGeneration != command.EvaluationGeneration ||
				session.CustomerID == nil || *session.CustomerID != lockedContract.CustomerID ||
				session.DecisionID == nil || *session.DecisionID != lockedContract.DecisionID ||
				(session.Status != model.OpenCheckoutSessionStatus && session.Status != model.ProcessingCheckoutSessionStatus) ||
				(session.ConfirmationAttemptID != nil && session.ConfirmationAttemptID.UUID() == command.ID) {
				return cerr.Conflict(fmt.Errorf("%s: linked checkout no longer authorizes this retry", op))
			}

			if err := uc.validateCheckoutRetryAdmission(ctx, tx, lockedContract, admission); err != nil {
				return err
			}

			now = uc.clock.Now().UTC()
			if !lockedContract.AllowsCheckoutPaymentInitiationAt(now) {
				return checkoutPaymentSessionExpiredError(fmt.Errorf("checkout payment deadline passed at %s", lockedContract.EffectivePaymentDeadline()))
			}

			created, createErr := attemptQ.CreateCheckoutWithItems(
				ctx,
				contractRow.ID,
				current.InstallmentID,
				current.AmountMinor,
				current.Currency,
				current.Channel,
				key,
				current.RequestFingerprint,
				optionalStringValue(current.TenantID),
				optionalStringValue(current.ContextID),
				current.ProviderCode,
				successURL,
				failureURL,
				cancelURL,
				current.Items,
				&current.ID,
				now,
				now,
			)
			if createErr != nil {
				return createErr
			}

			createdNow = true

			obligationID := strings.TrimSpace(optionalStringValue(current.FinancialCollectionObligationID))
			if obligationID != "" {
				bound, bindErr := attemptQ.BindCollectionObligationIfAbsent(ctx, created.ID, obligationID, now)
				if bindErr != nil {
					return bindErr
				}

				// Keep the immutable child items when binding the financial obligation.
				bound.Items = created.Items
				created = bound
			}

			// Enter processing atomically with the new admitted attempt, before
			// FC dispatch. A failure result can then safely reopen this checkout.
			if session.Status == model.OpenCheckoutSessionStatus {
				if _, err := sessionQ.UpdateStatus(ctx, session.ID, model.ProcessingCheckoutSessionStatus, now); err != nil {
					return err
				}
			}

			replaced = created
			return nil
		})
	})
	if err != nil {
		return model.PaymentAttempt{}, err
	}

	if createdNow {
		uc.observer.PaymentAttemptCreated(ctx, contractRow.ID, replaced.ID)
	}

	return replaced, nil
}

func validateCheckoutPaymentAttempt(
	attempt model.PaymentAttempt,
	input CreateContractInput,
	contractRow model.Contract,
	firstInstallment model.Installment,
	paymentReturnURL string,
) error {
	const op = "contractuc.validateCheckoutPaymentAttempt"

	if attempt.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose ||
		attempt.ContractID != contractRow.ID ||
		attempt.InstallmentID != firstInstallment.ID ||
		attempt.AmountMinor != contractRow.PayableNowAmountMinor ||
		attempt.Currency != contractRow.Currency ||
		attempt.Channel != model.GatewayPaymentChannel ||
		!isCheckoutPaymentIdempotencyKey(contractRow.ID, attempt.IdempotencyKey) ||
		attempt.RequestFingerprint != checkoutPaymentRequestFingerprint(input, contractRow) {
		return checkoutPaymentAttemptIdempotencyConflictError(fmt.Errorf("%s: checkout payment attempt does not match request", op))
	}

	if !sameOptionalString(attempt.ProviderCode, strings.TrimSpace(input.ProviderCode)) ||
		!sameOptionalString(attempt.SuccessReturnURL, paymentReturnURL) ||
		!sameOptionalString(attempt.FailureReturnURL, paymentReturnURL) ||
		!sameOptionalString(attempt.CancelReturnURL, paymentReturnURL) {
		return checkoutPaymentAttemptIdempotencyConflictError(fmt.Errorf("%s: checkout payment attempt context does not match request", op))
	}

	payable, ok := model.PayableAmountFromItems(attempt.Items)
	if !ok || payable != attempt.AmountMinor {
		return cerr.InternalError(fmt.Errorf("%s: checkout payment attempt snapshot is inconsistent", op))
	}

	return nil
}

func optionalTrimmedString(raw string) *string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil
	}

	return &value
}

func sameOptionalString(stored *string, expected string) bool {
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return stored == nil || strings.TrimSpace(*stored) == ""
	}

	return stored != nil && strings.TrimSpace(*stored) == expected
}
