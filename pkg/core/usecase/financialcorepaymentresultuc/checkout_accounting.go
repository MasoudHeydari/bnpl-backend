package financialcorepaymentresultuc

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// checkoutAccountingObservation preserves both the selected historical intent
// and the independent primary receipt; the selected status is never rewritten.
type checkoutAccountingObservation struct {
	SelectedID                model.PaymentAttemptID                    `json:"selected_attempt_id"`
	SelectedIntentID          string                                    `json:"selected_intent_id"`
	SelectedProviderAttemptID string                                    `json:"selected_provider_attempt_id"`
	Receipt                   extcheckoutpayment.ReceiptFirstAccounting `json:"receipt"`
}

func checkoutAccountingInput(input ProcessInput, selected model.PaymentAttempt, status extcheckoutpayment.GetPaymentStatusResult) (ProcessInput, error) {
	const op = "financialcorepaymentresultuc.checkoutAccountingInput"

	receipt := *status.ReceiptFirstAccounting
	if err := receipt.Validate(); err != nil {
		return ProcessInput{}, cerr.Conflict(fmt.Errorf("%s: %w", op, err))
	}
	if status.PaymentAttemptID != nil && storedPaymentIdentifier(selected.FinancialPaymentAttemptID) != *status.PaymentAttemptID {
		return ProcessInput{}, cerr.Conflict(fmt.Errorf("%s: Financial Core selected a different attempt", op))
	}

	// Capture the original event identity and raw payload for audit. The RPC
	// response, not the event's success hint, establishes the economic outcome.
	reported := input.reportedCheckoutIdentity()
	input.checkoutReportedIdentity = &reported
	proof := checkoutAccountingObservation{
		SelectedID:                selected.ID,
		SelectedIntentID:          input.PaymentIntentID,
		SelectedProviderAttemptID: storedPaymentIdentifier(selected.FinancialPaymentAttemptID),
		Receipt:                   receipt,
	}
	input.checkoutAccounting = &proof
	raw, err := json.Marshal(struct {
		ReportedEvent         json.RawMessage                     `json:"reported_event"`
		Accounting            checkoutAccountingObservation       `json:"authoritative_checkout_accounting"`
		SelectedStatus        extcheckoutpayment.PaymentStatus    `json:"selected_intent_status"`
		SelectedAttemptStatus *extcheckoutpayment.AttemptStatus   `json:"selected_attempt_status,omitempty"`
		SelectedFinality      *extcheckoutpayment.AttemptFinality `json:"selected_attempt_finality,omitempty"`
	}{input.RawPayload, proof, status.Status, status.AttemptStatus, status.AttemptFinality})
	if err != nil {
		return ProcessInput{}, fmt.Errorf("%s: preserve accounting evidence: %w", op, err)
	}
	input.RawPayload = raw

	input.ContractID = selected.ContractID
	input.PaymentIntentID = receipt.AppliedPaymentIntentID
	input.PaymentAttemptID = receipt.AppliedPaymentAttemptID
	input.InvoiceID = ""
	input.PaymentSessionID = ""
	input.PaymentStatus = model.SucceededFinancialPaymentResultStatus
	input.PaidAmountMinor = uint64(receipt.AmountMinor)
	input.Currency = receipt.Currency
	input.PaidAt = receipt.AccountedAt.UTC()
	input.FailureCode = nil

	return input, nil
}

// checkoutAccountingTarget resolves the receipt's actual attempt while the
// contract is locked. A missing target may be a lost Create ACK; never fall
// back to the latest attempt or acknowledge the evidence as fully processed.
func checkoutAccountingTarget(ctx context.Context, q repo.PaymentAttemptTxQueryer, input ProcessInput) (model.PaymentAttempt, error) {
	const op = "financialcorepaymentresultuc.checkoutAccountingTarget"
	attempt, err := q.GetByFinancialPaymentIntentIDWithItems(ctx, input.PaymentIntentID)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.PaymentAttempt{}, fmt.Errorf("%s: %w (applied attempt has no durable local locator)", op, ErrPaymentStillInFlight)
	}
	return attempt, err
}

// checkoutAccountingIdentity verifies exact stable-debt ownership, amount,
// currency, FC obligation and linked SEP lineage under the contract lock.
func checkoutAccountingIdentity(
	ctx context.Context,
	q repo.PaymentAttemptTxQueryer,
	input ProcessInput,
	actual model.PaymentAttempt,
	contract model.Contract,
) (checkoutPaymentIdentity, error) {
	const op = "financialcorepaymentresultuc.checkoutAccountingIdentity"

	proof := input.checkoutAccounting
	receipt := proof.Receipt
	selected, err := q.GetByIDWithItems(ctx, proof.SelectedID)
	if err != nil {
		return checkoutPaymentIdentity{}, err
	}
	if contract.ID != actual.ContractID || !sameCheckoutAccountingDebt(selected, actual) ||
		storedPaymentIdentifier(selected.FinancialPaymentIntentID) != proof.SelectedIntentID ||
		proof.SelectedProviderAttemptID == "" ||
		storedPaymentIdentifier(selected.FinancialPaymentAttemptID) != proof.SelectedProviderAttemptID ||
		storedPaymentIdentifier(actual.FinancialPaymentIntentID) != receipt.AppliedPaymentIntentID ||
		storedPaymentIdentifier(actual.FinancialPaymentAttemptID) != receipt.AppliedPaymentAttemptID ||
		actual.AmountMinor != uint64(receipt.AmountMinor) || actual.Currency != receipt.Currency ||
		(!input.InstallmentID.IsZero() && input.InstallmentID != actual.InstallmentID) ||
		contract.PayableNowAmountMinor != actual.AmountMinor || contract.Currency != actual.Currency {
		return checkoutPaymentIdentity{}, cerr.Conflict(fmt.Errorf("%s: primary accounting locator conflicts with the selected debt", op))
	}

	if err := requireCheckoutAccountingLineage(ctx, q, actual, selected); err != nil {
		return checkoutPaymentIdentity{}, err
	}

	// FC's linked SEP replacement explicitly preserves the original invoice,
	// source, amount and currency. Borrow the contract's invoice only from
	// an exact persisted attempt in that same SEP lineage.
	invoice := storedPaymentIdentifier(contract.FinancialInvoiceID)
	session := storedPaymentIdentifier(actual.FinancialPaymentSessionID)
	contractIntent := storedPaymentIdentifier(contract.FinancialPaymentIntentID)
	if invoice == "" || session == "" || contractIntent == "" {
		return checkoutPaymentIdentity{}, fmt.Errorf("%s: %w (checkout session evidence is not durable)", op, ErrPaymentStillInFlight)
	}
	if contractIntent != receipt.AppliedPaymentIntentID {
		anchor, lookupErr := q.GetByFinancialPaymentIntentIDWithItems(ctx, contractIntent)
		if lookupErr != nil {
			return checkoutPaymentIdentity{}, lookupErr
		}
		if err := requireCheckoutAccountingLineage(ctx, q, actual, anchor); err != nil {
			return checkoutPaymentIdentity{}, err
		}
	}
	return checkoutPaymentIdentity{invoice: invoice, session: session, attempt: receipt.AppliedPaymentAttemptID}, nil
}

func sameCheckoutAccountingDebt(a, b model.PaymentAttempt) bool {
	// Repository and schema both freeze the economic attempt snapshot.
	obligation := storedPaymentIdentifier(a.FinancialCollectionObligationID)
	return !a.ContractID.IsZero() && a.ContractID == b.ContractID &&
		!a.InstallmentID.IsZero() && a.InstallmentID == b.InstallmentID &&
		a.Purpose == model.CheckoutFirstInstallmentFinancialCorePaymentPurpose && a.Purpose == b.Purpose &&
		a.AmountMinor == b.AmountMinor && a.Currency == b.Currency &&
		obligation != "" && obligation == storedPaymentIdentifier(b.FinancialCollectionObligationID)
}

func requireCheckoutAccountingLineage(ctx context.Context, q repo.PaymentAttemptTxQueryer, a, b model.PaymentAttempt) error {
	const op = "financialcorepaymentresultuc.requireCheckoutAccountingLineage"
	if !sameCheckoutAccountingDebt(a, b) {
		return cerr.Conflict(fmt.Errorf("%s: primary receipt debt mismatch", op))
	}
	// One locator must be an ancestor of the other in the immutable SEP
	// chain. Ordinary definitive-failure retries cannot transfer proof.
	for _, pair := range [][2]model.PaymentAttempt{{a, b}, {b, a}} {
		current, target := pair[0], pair[1]
		visited := make(map[model.PaymentAttemptID]bool)
		for current.ID != target.ID && current.RetryOfAttemptID != nil && current.ReplacementSepAdmissionCommandID != nil {
			if visited[current.ID] {
				return cerr.Conflict(fmt.Errorf("%s: cyclic checkout lineage", op))
			}
			visited[current.ID] = true
			parent, err := q.GetByIDWithItems(ctx, *current.RetryOfAttemptID)
			if err != nil {
				return err
			}
			if !sameCheckoutAccountingDebt(parent, current) || parent.ClosedBySepAdmissionCommandID == nil ||
				*parent.ClosedBySepAdmissionCommandID != *current.ReplacementSepAdmissionCommandID {
				return cerr.Conflict(fmt.Errorf("%s: invalid recorded SEP predecessor", op))
			}
			current = parent
		}
		if current.ID == target.ID {
			return nil
		}
	}
	return cerr.Conflict(fmt.Errorf("%s: applied and selected attempts are not linked by SEP admission", op))
}

// persistCheckoutAccountingConflict preserves conflicting proof in the Inbox
// and reconciliation outbox without mutating any foreign or historical attempt.
func (uc *UseCase) persistCheckoutAccountingConflict(
	ctx context.Context,
	inboxQ repo.InboxTxQueryer,
	outboxQ repo.OutboxTxQueryer,
	inboxID model.InboxID,
	input ProcessInput,
	ack applicationAckContext,
	now time.Time,
	output *ProcessOutput,
) error {
	ack.Attempt = nil
	input.PaymentIntentID = input.checkoutAccounting.SelectedIntentID
	input.PaymentAttemptID = input.checkoutAccounting.SelectedProviderAttemptID
	return uc.persistCheckoutPaymentReconciliation(ctx, inboxQ, outboxQ, inboxID, input, ack,
		model.PaymentReferenceMismatchPaymentReconciliationReason, now, output)
}
