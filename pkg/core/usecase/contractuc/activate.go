package contractuc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ActivateFromFinancialCorePaymentResult activates a payment_pending contract after
// Financial Core reports a final successful payment result.
//
// Inbound payment-result consumers should prefer financialcorepaymentresultuc.Process
// for durable inbox handling.
func (uc *UseCase) ActivateFromFinancialCorePaymentResult(
	ctx context.Context,
	input ActivateFromFinancialCorePaymentResultInput,
) (ActivateOutput, error) {
	if err := validateActivateFromFinancialCorePaymentResultInput(input); err != nil {
		return ActivateOutput{}, err
	}

	contractID, err := resolveContractID(input)
	if err != nil {
		return ActivateOutput{}, err
	}

	now := uc.clock.Now().UTC()
	var output ActivateOutput

	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					if err := uc.lockActivationCustomer(ctx, tx, contractID); err != nil {
						return err
					}
					contractQ := uc.contract.Tx(tx)
					contractRow, lockErr := contractQ.LockByID(ctx, contractID)
					if lockErr != nil {
						return lockErr
					}

					if contractRow.Status == model.ExpiredContractStatus {
						return validateExpiredContractPayment(contractRow, input.PaidAt)
					}

					var activateErr error
					output, activateErr = uc.activateFromFinancialCorePaymentResultInTx(
						ctx,
						tx,
						input,
						contractRow,
						now,
					)

					if activateErr != nil {
						return activateErr
					}

					if output.Result == ActivateResultActivated {
						q := uc.paymentAttempt.Tx(tx)
						attempt, e := q.GetByContractIDAndPurposeWithItems(ctx, contractID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose)
						if e != nil {
							return e
						}
						_, e = q.MarkSucceeded(ctx, attempt.ID, input.FinancialPaymentAttemptID, input.PaidAt, now, now)
						return e
					}
					return nil
				},
			)
		},
	)
	if err != nil {
		return ActivateOutput{}, err
	}

	return output, nil
}

// ApplyCheckoutPaymentActivationInTx activates a payment_pending contract inside an existing transaction.
func (uc *UseCase) ApplyCheckoutPaymentActivationInTx(
	ctx context.Context,
	tx repo.Tx,
	input ActivateFromFinancialCorePaymentResultInput,
	contractRow model.Contract,
	now time.Time,
) (ActivateOutput, error) {
	return uc.activateFromFinancialCorePaymentResultInTx(
		ctx,
		tx,
		input,
		contractRow,
		now,
	)
}

func (uc *UseCase) activateFromFinancialCorePaymentResultInTx(
	ctx context.Context,
	tx repo.Tx,
	input ActivateFromFinancialCorePaymentResultInput,
	contractRow model.Contract,
	now time.Time,
) (ActivateOutput, error) {
	const op = "contractuc.UseCase.activateFromFinancialCorePaymentResultInTx"

	contractQ := uc.contract.Tx(tx)
	allocationQ := uc.checkoutDecisionAllocation.Tx(tx)
	installmentQ := uc.installment.Tx(tx)
	installmentChargeQ := uc.installmentCharge.Tx(tx)
	creditAccountQ := uc.creditAccount.Tx(tx)

	paymentAttemptQ := uc.paymentAttempt.Tx(tx)
	checkoutAttempt, attemptErr := paymentAttemptQ.GetByContractIDAndPurposeWithItems(
		ctx,
		contractRow.ID,
		model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
	)
	if attemptErr != nil {
		if cerr.IsCode(attemptErr, cerr.CodeResourceNotFound) {
			return ActivateOutput{}, newReconciliationError(
				model.UnknownPaymentAttemptPaymentReconciliationReason,
				fmt.Errorf("%s: checkout payment attempt is missing", op),
			)
		}

		return ActivateOutput{}, attemptErr
	}

	if isContractStateCompatibleWithAppliedCheckoutPayment(contractRow.Status) {
		return uc.resolveAlreadyAppliedCheckout(
			ctx,
			contractQ,
			installmentQ,
			contractRow,
			input,
			now,
		)
	}

	if contractRow.Status != model.PaymentPendingContractStatus {
		return ActivateOutput{}, newReconciliationError(
			model.InvalidContractStatePaymentReconciliationReason,
			fmt.Errorf("%s: contract status does not allow activation", op),
		)
	}

	if err := validateCheckoutPaymentAttemptIdentity(contractRow, checkoutAttempt, input); err != nil {
		return ActivateOutput{}, err
	}

	if err := validatePaymentOccurredInTime(contractRow, input.PaidAt); err != nil {
		return ActivateOutput{}, err
	}

	if input.Currency != contractRow.Currency {
		return ActivateOutput{}, newReconciliationError(
			model.PaymentCurrencyMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: payment currency does not match contract currency", op),
		)
	}

	if input.PaidAmountMinor != contractRow.PayableNowAmountMinor {
		return ActivateOutput{}, newReconciliationError(
			model.PaymentAmountMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: paid amount does not match payable now amount", op),
		)
	}

	if err := contractRow.Status.ValidateTransitionTo(model.ActiveContractStatus); err != nil {
		return ActivateOutput{}, cerr.InternalError(err)
	}

	allocation, err := allocationQ.LockByDecisionID(ctx, contractRow.DecisionID)
	if err != nil {
		return ActivateOutput{}, err
	}

	if err = validateAllocationPaidInTime(allocation, input.PaidAt); err != nil {
		return ActivateOutput{}, err
	}

	installments, err := installmentQ.LockByDecisionID(ctx, contractRow.DecisionID)
	if err != nil {
		return ActivateOutput{}, err
	}

	first, ok := firstInstallment(installments)
	if !ok {
		return ActivateOutput{}, newReconciliationError(
			model.PaymentReferenceMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: first installment is missing", op),
		)
	}

	if err = validateInstallmentsForActivation(contractRow, installments, first); err != nil {
		return ActivateOutput{}, err
	}

	decisionQ := uc.decision.Tx(tx)
	decision, err := decisionQ.GetByID(ctx, contractRow.DecisionID)
	if err != nil {
		return ActivateOutput{}, err
	}

	selected, err := uc.managedRuntime.HistoricalCheckout(ctx, tx, uc.checkoutPolicies, policy.Ref{
		ID:      decision.PolicyID,
		Version: decision.PolicyVersion,
	})
	if err != nil {
		return ActivateOutput{}, cerr.InternalError(fmt.Errorf("%s: resolve checkout policy: %w", op, err))
	}

	plan, err := buildContractPlan(selected, allocation, first)
	if err != nil {
		return ActivateOutput{}, cerr.InternalError(fmt.Errorf("%s: rebuild contract plan: %w", op, err))
	}

	if !plan.FirstInstallmentPaidOnActivation || plan.ActivationMode != selected.Terms().ActivationMode {
		return ActivateOutput{}, cerr.InternalError(fmt.Errorf("%s: policy contract plan no longer matches checkout activation", op))
	}

	// Anchor recurring dues to the authoritative FC payment time when present so
	// provisional decision-time dates never become final contractual dates after
	// a delayed activation. The checkout-payment installment keeps its original
	// decision-anchored deadline inside finalizeOfferedInstallmentDueDatesAtActivation.
	//
	// Jalali and calendar-day cadence use the civil date in the business
	// timezone. UTC midnight can already be the next Tehran calendar day, so
	// the same absolute instant must be interpreted in BusinessLocation before
	// schedule generation. Persistence remains timestamptz.
	activationAt := input.PaidAt
	if activationAt.IsZero() {
		activationAt = now
	}

	activationAt = activationAt.In(uc.clock.BusinessLocation())

	installments, err = finalizeOfferedInstallmentDueDatesAtActivation(
		ctx,
		installmentQ,
		selected,
		contractRow,
		installments,
		plan,
		activationAt,
		now,
	)
	if err != nil {
		return ActivateOutput{}, err
	}

	first, ok = firstInstallment(installments)
	if !ok {
		return ActivateOutput{}, newReconciliationError(
			model.PaymentReferenceMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: first installment is missing after schedule finalization", op),
		)
	}

	// Lock, validate, and classify the exact first-installment charge rows before any
	// mutation so customer-payable debit and credit components are finalized and all monetary
	// invariants hold against one exact payable amount.
	settlement, err := lockClassifyFirstInstallmentCharges(
		ctx,
		installmentChargeQ,
		contractRow,
		first,
		checkoutAttempt.Items,
		input,
	)
	if err != nil {
		return ActivateOutput{}, err
	}

	remainingPrincipal := contractRow.ApprovedFinancedAmountMinor - first.PrincipalAmountMinor

	// The capacity decision was made before the payment session was opened.
	// Do not re-evaluate the current limit after Financial Core reports success:
	// the customer has already paid. We only lock the account here so exposure
	// and its immutable journal entry are committed atomically with activation.
	creditAccount, err := creditAccountQ.LockByID(ctx, contractRow.CreditAccountID)
	if err != nil {
		return ActivateOutput{}, err
	}

	if creditAccount.Currency != contractRow.Currency {
		return ActivateOutput{}, cerr.InternalError(fmt.Errorf("%s: contract credit account currency mismatch", op))
	}

	if err = first.Status.ValidateTransitionTo(model.PaidInstallmentStatus); err != nil {
		return ActivateOutput{}, cerr.InternalError(err)
	}

	for _, installment := range remainingInstallments(installments) {
		nextStatus := model.ScheduledInstallmentStatus
		if !installment.DueAt.After(now) {
			nextStatus = model.DueInstallmentStatus
		}

		if err = installment.Status.ValidateTransitionTo(nextStatus); err != nil {
			return ActivateOutput{}, cerr.InternalError(err)
		}
	}

	boundContract, err := contractQ.BindSuccessfulCheckoutPaymentIdentity(
		ctx,
		contractRow.ID,
		input.InvoiceID,
		input.PaymentIntentID,
		input.PaymentSessionID,
		normalizeOptionalProviderAttemptID(input.FinancialPaymentAttemptID),
		now,
	)
	if err != nil {
		return ActivateOutput{}, err
	}

	contractRow = boundContract

	paymentReference := input.PaymentIntentID
	paymentReferencePtr := &paymentReference

	activatedContract, err := contractQ.MarkActive(
		ctx,
		contractRow.ID,
		paymentReferencePtr,
		&checkoutAttempt.ID,
		normalizeOptionalProviderAttemptID(input.FinancialPaymentAttemptID),
		remainingPrincipal,
		input.PaidAt,
		now,
	)
	if err != nil {
		return ActivateOutput{}, err
	}

	updatedRemaining := make([]model.Installment, 0, len(installments)-1)
	for _, installment := range remainingInstallments(installments) {
		nextStatus := model.ScheduledInstallmentStatus
		if !installment.DueAt.After(now) {
			nextStatus = model.DueInstallmentStatus
		}

		updated, markErr := installmentQ.MarkScheduledOrDue(
			ctx,
			installment.ID,
			contractRow.ID,
			nextStatus,
			now,
		)
		if markErr != nil {
			return ActivateOutput{}, markErr
		}

		updatedRemaining = append(updatedRemaining, updated)
	}

	paidChargeCount, err := installmentChargeQ.MarkSnapshottedChargeIDsPaid(
		ctx,
		settlement.PaidChargeIDs,
		input.PaidAt,
		now,
	)
	if err != nil {
		return ActivateOutput{}, err
	}

	if paidChargeCount != int64(len(settlement.PaidChargeIDs)) {
		return ActivateOutput{}, cerr.InternalError(fmt.Errorf(
			"%s: unexpected first installment paid charge count %d, expected %d", op, paidChargeCount,
			len(settlement.PaidChargeIDs),
		))
	}

	// Merchant/platform accounting components become applied before installment closure.
	firstAppliedCount, err := installmentChargeQ.MarkChargeIDsApplied(
		ctx,
		settlement.AppliedChargeIDs,
		now,
	)
	if err != nil {
		return ActivateOutput{}, err
	}

	if firstAppliedCount != int64(len(settlement.AppliedChargeIDs)) {
		return ActivateOutput{}, cerr.InternalError(fmt.Errorf(
			"%s: unexpected first installment applied charge count %d, expected %d", op, firstAppliedCount,
			len(settlement.AppliedChargeIDs),
		))
	}
	firstPaid, err := installmentQ.MarkPaid(
		ctx,
		first.ID,
		contractRow.ID,
		input.PaidAmountMinor,
		input.PaidAt,
		now,
	)
	if err != nil {
		return ActivateOutput{}, err
	}

	remainingIDs := installmentIDs(updatedRemaining)
	appliedChargeCount, err := installmentChargeQ.MarkOfferedChargesAppliedByInstallmentIDs(
		ctx,
		remainingIDs,
		now,
	)
	if err != nil {
		return ActivateOutput{}, err
	}

	appliedChargeCount += firstAppliedCount

	if remainingPrincipal > 0 {
		updatedAccount, addErr := creditAccountQ.AddExposure(ctx, creditAccount.ID, remainingPrincipal, now)
		if addErr != nil {
			return ActivateOutput{}, addErr
		}

		debitOccurredAt := input.PaidAt
		if debitOccurredAt.IsZero() {
			debitOccurredAt = now
		}

		creditTransaction, appendErr := creditAccountQ.AppendTransaction(
			ctx,
			creditAccount.ID,
			model.ExposureIncreasedCreditTransactionType,
			remainingPrincipal,
			contractRow.Currency,
			model.ContractActivatedCreditTransactionReason,
			model.ContractCreditTransactionReferenceType,
			contractRow.ID.UUID(),
			debitOccurredAt,
			now,
		)
		if appendErr != nil {
			return ActivateOutput{}, appendErr
		}

		if err = uc.enqueueCreditDebitedNotification(
			ctx,
			tx,
			activatedContract,
			updatedAccount,
			creditTransaction,
			remainingPrincipal,
			debitOccurredAt,
		); err != nil {
			return ActivateOutput{}, err
		}
	}

	return ActivateOutput{
		Result:                         ActivateResultActivated,
		Contract:                       activatedContract,
		FirstInstallment:               firstPaid,
		RemainingInstallments:          updatedRemaining,
		PaidChargeCount:                paidChargeCount,
		AppliedChargeCount:             appliedChargeCount,
		AddedActiveExposureAmountMinor: remainingPrincipal,
	}, nil
}

// isContractStateCompatibleWithAppliedCheckoutPayment reports whether a contract state can
// back an already-applied checkout first-installment payment acknowledgement.
func isContractStateCompatibleWithAppliedCheckoutPayment(status model.ContractStatus) bool {
	switch status {
	case model.ActiveContractStatus,
		model.CancelingContractStatus,
		model.CanceledContractStatus,
		model.CompletedContractStatus:
		return true

	default:
		return false
	}
}

// resolveAlreadyAppliedCheckout handles a duplicate successful checkout payment for a contract
// already in an applied-compatible state. It proves the first installment is paid and validates
// the payment against immutable persisted application evidence, then safely enriches missing
// final provider-attempt audit metadata before returning an already-applied result.
//
// It deliberately proves replay from immutable application evidence. Financial
// components of the paid installment remain permanently closed to mutation.
func (uc *UseCase) resolveAlreadyAppliedCheckout(
	ctx context.Context,
	contractQ repo.ContractTxQueryer,
	installmentQ repo.InstallmentTxQueryer,
	contractRow model.Contract,
	input ActivateFromFinancialCorePaymentResultInput,
	now time.Time,
) (ActivateOutput, error) {
	const op = "contractuc.UseCase.resolveAlreadyAppliedCheckout"

	if err := validateCheckoutAlreadyAppliedIdentity(contractRow, input); err != nil {
		return ActivateOutput{}, err
	}

	// Lock installment rows for the decision so the first installment paid-state proof uses
	// a locked row rather than a non-locking read.
	installments, lockErr := installmentQ.LockByDecisionID(ctx, contractRow.DecisionID)
	if lockErr != nil {
		return ActivateOutput{}, lockErr
	}

	first, ok := firstInstallment(installments)
	if !ok {
		return ActivateOutput{}, newReconciliationError(
			model.PaymentReferenceMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: first installment is missing", op),
		)
	}

	if first.ContractID == nil || *first.ContractID != contractRow.ID {
		return ActivateOutput{}, newReconciliationError(
			model.PaymentReferenceMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: first installment does not belong to the contract", op),
		)
	}

	if first.Status != model.PaidInstallmentStatus {
		return ActivateOutput{}, newReconciliationError(
			model.InvalidInstallmentStatePaymentReconciliationReason,
			fmt.Errorf("%s: first installment is not paid for an active checkout contract", op),
		)
	}

	if err := validateCheckoutPaymentAlreadyApplied(contractRow, first, input); err != nil {
		return ActivateOutput{}, err
	}

	enrichedContract, err := uc.enrichSuccessfulProviderAttemptID(
		ctx,
		contractQ,
		contractRow,
		input,
		now,
	)
	if err != nil {
		return ActivateOutput{}, err
	}

	return ActivateOutput{
		Result:                         ActivateResultAlreadyActive,
		Contract:                       enrichedContract,
		FirstInstallment:               first,
		RemainingInstallments:          remainingInstallments(installments),
		AddedActiveExposureAmountMinor: 0,
	}, nil
}

// enrichSuccessfulProviderAttemptID fills in the final successful provider-attempt id when it
// is currently absent and the incoming payment supplies one. Conflicting non-empty values are
// rejected by validateCheckoutAlreadyAppliedIdentity before this point, so enrichment only
// occurs when the stored value is NULL.
func (uc *UseCase) enrichSuccessfulProviderAttemptID(
	ctx context.Context,
	contractQ repo.ContractTxQueryer,
	contractRow model.Contract,
	input ActivateFromFinancialCorePaymentResultInput,
	now time.Time,
) (model.Contract, error) {
	incoming := normalizeOptionalProviderAttemptID(input.FinancialPaymentAttemptID)
	if incoming == nil {
		return contractRow, nil
	}

	if contractRow.SuccessfulFinancialPaymentAttemptID != nil {
		return contractRow, nil
	}

	return contractQ.EnrichSuccessfulFinancialPaymentAttemptID(ctx, contractRow.ID, *incoming, now)
}

// validateCheckoutPaymentAlreadyApplied proves a duplicate successful checkout payment matches
// the original application using only immutable persisted evidence.
//
// The immutable cash commitment and applied paid amount prove the aggregate.
// TotalAmountMinor is the original contractual amount and may differ after valid
// pre-payment discounts or fees. Paid components cannot be changed afterward.

func validateCheckoutPaymentAlreadyApplied(
	contractRow model.Contract,
	first model.Installment,
	input ActivateFromFinancialCorePaymentResultInput,
) error {
	const op = "contractuc.validateCheckoutPaymentAlreadyApplied"

	if input.Currency != contractRow.Currency || input.Currency != first.Currency {
		return newReconciliationError(
			model.PaymentCurrencyMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: payment currency does not match contract and first installment currency", op),
		)
	}

	if first.PaidAt == nil {
		return newReconciliationError(
			model.InvalidInstallmentStatePaymentReconciliationReason,
			fmt.Errorf("%s: first installment has no recorded paid_at for an applied checkout payment", op),
		)
	}

	if input.PaidAmountMinor != contractRow.PayableNowAmountMinor ||
		input.PaidAmountMinor != first.PaidAmountMinor {
		return newReconciliationError(
			model.PaymentAmountMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: paid amount does not match the applied checkout payment evidence", op),
		)
	}

	return nil
}

// firstInstallmentChargeTransitions holds the exact charge IDs that must transition during
// first-installment checkout activation after pre-mutation validation succeeds.
type firstInstallmentChargeTransitions struct {
	PaidChargeIDs    []model.InstallmentChargeID
	AppliedChargeIDs []model.InstallmentChargeID
}

// lockClassifyFirstInstallmentCharges locks the exact charge rows snapshotted for the first
// installment, validates them, classifies their settlement lifecycle by payer/effect/status,
// and asserts the full first-installment monetary equality before any mutation. It returns a
// ReconciliationError when the charge snapshot cannot back an exact first-installment payment.
func lockClassifyFirstInstallmentCharges(
	ctx context.Context,
	installmentChargeQ repo.InstallmentChargeTxQueryer,
	contractRow model.Contract,
	first model.Installment,
	items []model.PaymentAttemptItem,
	input ActivateFromFinancialCorePaymentResultInput,
) (firstInstallmentChargeTransitions, error) {
	const op = "contractuc.lockClassifyFirstInstallmentCharges"

	charges, err := installmentChargeQ.ListByInstallmentIDs(ctx, []model.InstallmentID{first.ID})
	if err != nil {
		return firstInstallmentChargeTransitions{}, err
	}

	locked, err := installmentChargeQ.LockByIDs(ctx, installmentChargeIDs(charges))
	if err != nil {
		return firstInstallmentChargeTransitions{}, err
	}

	if err := validateCheckoutPaymentAttemptSnapshot(first, locked, items); err != nil {
		return firstInstallmentChargeTransitions{}, err
	}

	transitions, classifyErr := classifyFirstInstallmentChargesForActivation(first, contractRow.Currency, locked)
	if classifyErr != nil {
		return firstInstallmentChargeTransitions{}, classifyErr
	}

	if feeErr := validateFirstInstallmentFeeSnapshot(first, locked); feeErr != nil {
		return firstInstallmentChargeTransitions{}, feeErr
	}

	payable, ok, err := model.CustomerPayableAmount(first, locked)
	if err != nil {
		return firstInstallmentChargeTransitions{}, newReconciliationError(
			model.InvalidInstallmentStatePaymentReconciliationReason,
			fmt.Errorf("%s: first installment payable amount is invalid: %w", op, err),
		)
	}

	if !ok {
		return firstInstallmentChargeTransitions{}, newReconciliationError(
			model.PaymentAmountMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: first installment payable amount could not be computed", op),
		)
	}

	if err = validateFirstInstallmentMonetaryEquality(contractRow, first, payable, input); err != nil {
		return firstInstallmentChargeTransitions{}, err
	}

	return transitions, nil
}

// validateFirstInstallmentFeeSnapshot proves the first installment's customer
// financing fee (installment.base_fee_amount_minor) is carried into the
// customer payable amount by customer-paid bnpl_fee charges of exactly the
// same total. A non-zero first-installment fee therefore always appears in the
// payment attempt snapshot, the Financial Core obligation, and activation.
func validateFirstInstallmentFeeSnapshot(first model.Installment, charges []model.InstallmentCharge) error {
	const op = "contractuc.validateFirstInstallmentFeeSnapshot"

	var feeTotal uint64

	for _, charge := range charges {
		if charge.ChargeType != model.BNPLFeeInstallmentChargeType {
			continue
		}

		if charge.PayerType != model.CustomerInstallmentChargePayerType {
			return newReconciliationError(
				model.FirstInstallmentChargePolicyInconsistentPaymentReconciliationReason,
				fmt.Errorf("%s: bnpl fee charge must be customer-paid", op),
			)
		}

		sum, err := model.AddAmountMinor(feeTotal, charge.AmountMinor)
		if err != nil {
			return newReconciliationError(
				model.FirstInstallmentChargePolicyInconsistentPaymentReconciliationReason,
				fmt.Errorf("%s: bnpl fee sum: %w", op, err),
			)
		}

		feeTotal = sum
	}

	if feeTotal != first.BaseFeeAmountMinor {
		return newReconciliationError(
			model.FirstInstallmentChargePolicyInconsistentPaymentReconciliationReason,
			fmt.Errorf("%s: first installment base fee does not match bnpl fee charges", op),
		)
	}

	return nil
}

func validateCheckoutPaymentAttemptSnapshot(
	first model.Installment,
	charges []model.InstallmentCharge,
	items []model.PaymentAttemptItem,
) error {
	const op = "contractuc.validateCheckoutPaymentAttemptSnapshot"

	if len(items) == 0 {
		return newReconciliationError(
			model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
			fmt.Errorf("%s: checkout payment attempt snapshot is missing", op),
		)
	}

	payable, ok := model.PayableAmountFromItems(items)
	if !ok || payable == 0 {
		return newReconciliationError(
			model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
			fmt.Errorf("%s: checkout payment attempt snapshot total is inconsistent", op),
		)
	}

	principalCount := 0
	upfrontCount := 0
	snapshotCharges := make(map[uuid.UUID]model.PaymentAttemptItem)
	for _, item := range items {
		switch item.ItemType {
		case model.PrincipalPaymentAttemptItemType:
			principalCount++
			if item.SourceID != first.ID.UUID() ||
				item.AmountMinor != first.PrincipalAmountMinor ||
				item.Effect != model.DebitPaymentAttemptItemEffect {
				return newReconciliationError(
					model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
					fmt.Errorf("%s: checkout payment attempt principal snapshot is inconsistent", op),
				)
			}

		case model.UpfrontPaymentAttemptItemType:
			upfrontCount++
			if item.SourceID != first.ID.UUID() ||
				item.AmountMinor != first.UpfrontAmountMinor ||
				item.Effect != model.DebitPaymentAttemptItemEffect {
				return newReconciliationError(
					model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
					fmt.Errorf("%s: checkout payment attempt upfront snapshot is inconsistent", op),
				)
			}

		case model.ChargePaymentAttemptItemType:
			if item.SourceID == uuid.Nil {
				return newReconciliationError(
					model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
					fmt.Errorf("%s: checkout payment attempt charge snapshot has an empty source", op),
				)
			}

			if _, exists := snapshotCharges[item.SourceID]; exists {
				return newReconciliationError(
					model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
					fmt.Errorf("%s: checkout payment attempt charge snapshot is duplicated", op),
				)
			}

			snapshotCharges[item.SourceID] = item

		default:
			return newReconciliationError(
				model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
				fmt.Errorf("%s: checkout payment attempt snapshot contains an unsupported item type", op),
			)
		}
	}

	if principalCount != 1 {
		return newReconciliationError(
			model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
			fmt.Errorf("%s: checkout payment attempt snapshot must contain exactly one principal item", op),
		)
	}

	expectedUpfrontCount := 0
	if first.UpfrontAmountMinor > 0 {
		expectedUpfrontCount = 1
	}

	if upfrontCount != expectedUpfrontCount {
		return newReconciliationError(
			model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
			fmt.Errorf("%s: checkout payment attempt snapshot has an inconsistent upfront item count", op),
		)
	}

	matchedCharges := 0
	for _, charge := range charges {
		if !model.IsCustomerPayableCharge(charge) {
			continue
		}

		item, exists := snapshotCharges[charge.ID.UUID()]
		if !exists {
			return newReconciliationError(
				model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
				fmt.Errorf("%s: customer-payable first-installment charge is missing from the checkout snapshot", op),
			)
		}

		effect, effectErr := charge.ChargeType.CustomerPaymentChargeEffect()
		if effectErr != nil || item.AmountMinor != charge.AmountMinor || item.Effect != effect {
			return newReconciliationError(
				model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
				fmt.Errorf("%s: checkout payment attempt charge snapshot is inconsistent", op),
			)
		}

		matchedCharges++
	}

	if matchedCharges != len(snapshotCharges) {
		return newReconciliationError(
			model.PaymentAttemptSnapshotInconsistentPaymentReconciliationReason,
			fmt.Errorf("%s: checkout payment attempt snapshot references missing or non-payable charges", op),
		)
	}

	return nil
}

// classifyFirstInstallmentChargesForActivation validates every locked first-installment charge
// row and returns the exact paid/applied transition IDs for a new checkout activation.
//
// It does not access repositories or mutate rows. Every charge that participates in
// activation must currently be offered; incompatible statuses are classified as
// reconciliation_required before any domain mutation can begin.
func classifyFirstInstallmentChargesForActivation(
	firstInstallment model.Installment,
	contractCurrency model.Currency,
	charges []model.InstallmentCharge,
) (firstInstallmentChargeTransitions, error) {
	const op = "contractuc.classifyFirstInstallmentChargesForActivation"

	transitions := firstInstallmentChargeTransitions{
		PaidChargeIDs:    make([]model.InstallmentChargeID, 0, len(charges)),
		AppliedChargeIDs: make([]model.InstallmentChargeID, 0, len(charges)),
	}

	for _, charge := range charges {
		if charge.InstallmentID != firstInstallment.ID {
			return firstInstallmentChargeTransitions{}, newReconciliationError(
				model.InvalidInstallmentStatePaymentReconciliationReason,
				fmt.Errorf("%s: installment charge does not belong to the first installment", op),
			)
		}

		if charge.AmountMinor == 0 {
			return firstInstallmentChargeTransitions{}, newReconciliationError(
				model.InvalidInstallmentStatePaymentReconciliationReason,
				fmt.Errorf("%s: installment charge amount must be positive", op),
			)
		}

		if charge.Currency != contractCurrency || charge.Currency != firstInstallment.Currency {
			return firstInstallmentChargeTransitions{}, newReconciliationError(
				model.PaymentCurrencyMismatchPaymentReconciliationReason,
				fmt.Errorf("%s: installment charge currency does not match contract and first installment", op),
			)
		}

		if err := validateFirstInstallmentChargeStatusForActivation(charge); err != nil {
			return firstInstallmentChargeTransitions{}, err
		}

		bucket, classifyErr := classifyFirstInstallmentChargePolicy(charge)
		if classifyErr != nil {
			return firstInstallmentChargeTransitions{}, classifyErr
		}

		switch bucket {
		case firstInstallmentChargeBucketCustomerPaid:
			transitions.PaidChargeIDs = append(transitions.PaidChargeIDs, charge.ID)

		case firstInstallmentChargeBucketApplied:
			transitions.AppliedChargeIDs = append(transitions.AppliedChargeIDs, charge.ID)
		}
	}

	transitions.PaidChargeIDs = dedupeInstallmentChargeIDs(transitions.PaidChargeIDs)
	transitions.AppliedChargeIDs = dedupeInstallmentChargeIDs(transitions.AppliedChargeIDs)

	return transitions, nil
}

// validateFirstInstallmentChargeStatusForActivation requires every charge participating in a
// new checkout activation to still be offered. Incompatible lifecycle states are classified
// as reconciliation before mutation so the consumer does not retry a permanent inconsistency.
func validateFirstInstallmentChargeStatusForActivation(charge model.InstallmentCharge) error {
	const op = "contractuc.validateFirstInstallmentChargeStatusForActivation"

	if charge.ChargeStatus == model.OfferedInstallmentChargeStatus {
		return nil
	}

	return newReconciliationError(
		model.FirstInstallmentChargeStateInconsistentPaymentReconciliationReason,
		fmt.Errorf(
			"%s: first installment charge %s has incompatible status %q for activation", op, charge.ID,
			charge.ChargeStatus,
		),
	)
}

type firstInstallmentChargeBucket int

const (
	firstInstallmentChargeBucketCustomerPaid firstInstallmentChargeBucket = iota
	firstInstallmentChargeBucketApplied
)

// classifyFirstInstallmentChargePolicy separates customer settlement effects from
// merchant/platform accounting. Credits are consumed as waived, never cash-paid.
func classifyFirstInstallmentChargePolicy(charge model.InstallmentCharge) (firstInstallmentChargeBucket, error) {
	if _, err := charge.ChargeType.CustomerPaymentChargeEffect(); err != nil {
		return 0, newReconciliationError(model.FirstInstallmentChargePolicyInconsistentPaymentReconciliationReason, err)
	}

	if charge.RecipientType != model.PlatformInstallmentChargeRecipientType && charge.RecipientType != model.MerchantInstallmentChargeRecipientType && charge.RecipientType != model.CustomerInstallmentChargeRecipientType {
		return 0, newReconciliationError(model.FirstInstallmentChargePolicyInconsistentPaymentReconciliationReason, fmt.Errorf("invalid charge recipient"))
	}
	switch charge.PayerType {
	case model.CustomerInstallmentChargePayerType:
		return firstInstallmentChargeBucketCustomerPaid, nil

	case model.MerchantInstallmentChargePayerType, model.PlatformInstallmentChargePayerType:
		return firstInstallmentChargeBucketApplied, nil

	default:
		return 0, newReconciliationError(model.FirstInstallmentChargePolicyInconsistentPaymentReconciliationReason, fmt.Errorf("invalid charge payer"))
	}
}

// validateFirstInstallmentMonetaryEquality asserts that the incoming paid amount, contract
// payable-now, first installment total, and computed customer payable are all exactly equal
// in the contract currency.
func validateFirstInstallmentMonetaryEquality(
	contractRow model.Contract,
	first model.Installment,
	computedPayable uint64,
	input ActivateFromFinancialCorePaymentResultInput,
) error {
	const op = "contractuc.validateFirstInstallmentMonetaryEquality"

	if input.Currency != contractRow.Currency || input.Currency != first.Currency {
		return newReconciliationError(
			model.PaymentCurrencyMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: payment currency does not match contract and first installment currency", op),
		)
	}

	if computedPayable != contractRow.PayableNowAmountMinor {
		return newReconciliationError(model.PaymentAmountMismatchPaymentReconciliationReason, fmt.Errorf("%s: computed aggregate does not match contract cash commitment", op))
	}

	if input.PaidAmountMinor != contractRow.PayableNowAmountMinor {
		return newReconciliationError(
			model.PaymentAmountMismatchPaymentReconciliationReason,
			fmt.Errorf("%s: paid amount does not match contract payable now amount", op),
		)
	}

	return nil
}

func validateActivateFromFinancialCorePaymentResultInput(
	input ActivateFromFinancialCorePaymentResultInput,
) error {
	if input.ContractID.IsZero() &&
		(input.SourceType == "" || input.SourceID == "") {
		return contractIDOrPaymentResultSourceRequiredError()
	}

	if input.InvoiceID == "" {
		return invoiceIDRequiredError()
	}

	if input.PaymentIntentID == "" {
		return paymentIntentIDRequiredError()
	}

	if input.PaymentSessionID == "" {
		return paymentSessionIDRequiredError()
	}

	if input.PaidAmountMinor == 0 {
		return paidAmountMinorRequiredError()
	}

	if input.Currency == "" {
		return currencyRequiredError()
	}

	if input.PaidAt.IsZero() {
		return paidAtRequiredError()
	}

	if input.EventID == "" {
		return eventIDRequiredError()
	}

	if input.EventOccurredAt.IsZero() {
		return eventOccurredAtRequiredError()
	}

	return nil
}

func validateInstallmentsForActivation(
	contractRow model.Contract,
	installments []model.Installment,
	first model.Installment,
) error {
	const op = "contractuc.validateInstallmentsForActivation"

	if len(installments) == 0 {
		return cerr.InternalError(fmt.Errorf("%s: installments are missing", op))
	}

	for _, installment := range installments {
		if installment.ContractID == nil || *installment.ContractID != contractRow.ID {
			return cerr.InternalError(
				fmt.Errorf("%s: installment does not belong to contract", op),
			)
		}

		if installment.Status != model.OfferedInstallmentStatus {
			return cerr.InternalError(
				fmt.Errorf("%s: installment status does not allow activation", op),
			)
		}

		if installment.PrincipalAmountMinor == 0 || installment.TotalAmountMinor == 0 {
			return cerr.InternalError(fmt.Errorf("%s: installment amounts must be positive", op))
		}
	}

	if err := validateInstallmentSchedule(
		installments,
		contractRow.InstallmentCount,
		contractRow.ApprovedFinancedAmountMinor,
	); err != nil {
		return err
	}

	if first.Status != model.OfferedInstallmentStatus {
		return cerr.InternalError(
			fmt.Errorf("%s: first installment status does not allow activation", op),
		)
	}

	return nil
}
