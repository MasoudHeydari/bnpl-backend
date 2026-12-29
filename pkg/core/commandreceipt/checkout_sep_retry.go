package commandreceipt

import (
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CheckoutSepRetryAdmissionOperation identifies an admission, not the subsequent
// replacement or an accounting receipt.
const CheckoutSepRetryAdmissionOperation = "checkout.sep_retry.admit"

// CheckoutSepRetryAdmissionCommandID is stable for the exact predecessor and
// affirmative buyer command. The locked journal fence prohibits a competing
// operation unless all previous dispatches were explicitly refused by FC.
func CheckoutSepRetryAdmissionCommandID(predecessor model.PaymentAttemptID, buyerCommandID uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.checkout.sep-retry.admit.v1:"+predecessor.String()+":"+buyerCommandID.String()))
}

// CheckoutSepRetryIntent records the stable economic source, authenticated
// customer, and technical predecessor in the existing financial execution
// journal. The caller must construct it from locked domain records.
type CheckoutSepRetryIntent struct {
	// These fields identify the authenticated affirmative buyer action and
	// server-owned disclosure presented for the exact predecessor.
	BuyerSubjectID     model.ExternalSubjectID
	ExternalCustomerID model.ExternalCustomerID
	ClientCommandID    uuid.UUID
	DisclosureText     string

	CustomerID             model.CustomerID
	ContractID             model.ContractID
	InstallmentID          model.InstallmentID
	PredecessorID          model.PaymentAttemptID
	CollectionObligationID string
	PreviousIntentID       string
	PreviousAttemptID      string
	AmountMinor            uint64
	Currency               model.Currency
	Consent                model.SepRetryConsent
}

// ValidatePredecessor binds immutable consent and command scope to the local
// debt. This is identity validation only: it never authorizes a retry on the
// basis of local state, time, or the absence of an observed payment result.
func (i CheckoutSepRetryIntent) ValidatePredecessor(customerID model.CustomerID, attempt model.PaymentAttempt) error {
	const op = "commandreceipt.CheckoutSepRetryIntent.ValidatePredecessor"

	if err := i.Consent.Validate(); err != nil {
		return cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	if i.CustomerID.IsZero() || i.CustomerID != customerID || i.ContractID.IsZero() ||
		i.InstallmentID.IsZero() || i.PredecessorID.IsZero() ||
		i.PredecessorID != attempt.ID || i.ContractID != attempt.ContractID || i.InstallmentID != attempt.InstallmentID ||
		i.AmountMinor == 0 || i.AmountMinor != attempt.AmountMinor || !i.Currency.IsValid() || i.Currency != attempt.Currency ||
		attempt.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose ||
		!matchesNonemptyReference(attempt.FinancialCollectionObligationID, i.CollectionObligationID) ||
		!matchesNonemptyReference(attempt.FinancialPaymentIntentID, i.PreviousIntentID) ||
		!matchesNonemptyReference(attempt.FinancialPaymentAttemptID, i.PreviousAttemptID) ||
		i.ClientCommandID == uuid.Nil || i.Consent.OperationID != CheckoutSepRetryAdmissionCommandID(i.PredecessorID, i.ClientCommandID) {
		return cerr.IdempotencyConflict(fmt.Errorf("%s: retry command does not match the checkout predecessor", op))
	}

	return nil
}

func matchesNonemptyReference(reference *string, expected string) bool {
	return reference != nil && expected != "" && *reference == expected
}

// CheckoutSepRetryPrerequisite verifies the committed admission from the exact
// immutable command. It is usable inside the existing financial command claim
// transaction. The returned prerequisite is not evidence of provider finality;
// the replacement still requires FC's own positive-receipt fence.
func CheckoutSepRetryPrerequisite(intent CheckoutSepRetryIntent, admissionID string) ExecutionPrerequisite {
	return ExecutionPrerequisite{
		CommandID: CheckoutSepRetryAdmissionCommandID(intent.PredecessorID, intent.ClientCommandID),
		Operation: CheckoutSepRetryAdmissionOperation,
		Validate: func(row repo.FinancialCommandExecution) error {
			const op = "commandreceipt.CheckoutSepRetryPrerequisite"

			var stored CheckoutSepRetryIntent
			err := json.Unmarshal(row.ImmutableInput, &stored)
			if err != nil {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: decode immutable admission input: %w", op, err))
			}

			fingerprint, err := Fingerprint(intent)
			if err != nil {
				return err
			}

			if stored != intent || row.Fingerprint != fingerprint ||
				intent.Consent.OperationID != row.CommandID || intent.PredecessorID.IsZero() {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: admission does not belong to the original checkout command", op))
			}

			var admission model.SepRetryAdmission
			err = json.Unmarshal(row.Result, &admission)
			if err != nil {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: decode admission result: %w", op, err))
			}

			if err := admission.Validate(intent.PreviousIntentID, intent.PreviousAttemptID, intent.Consent.Mode); err != nil {
				return cerr.Conflict(fmt.Errorf("%s: invalid authoritative admission: %w", op, err))
			}

			if admission.ID != admissionID || admission.Status != model.SepRetryRecordedUnconsumed {
				return cerr.Conflict(fmt.Errorf("%s: admission is not the expected unconsumed grant", op))
			}

			return nil
		},
	}
}
