package commandreceipt

import (
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CollectionSepRetryAdmissionOperation journals a grant against one immutable
// collection snapshot and predecessor; it is not a provider Start receipt.
const CollectionSepRetryAdmissionOperation = "collection.sep_retry.admit"

// CollectionSepRetryAdmissionCommandID derives one stable operation for the
// exact local collection root and FC predecessor attempt.
func CollectionSepRetryAdmissionCommandID(batchID uuid.UUID, previousAttemptID string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.collection.sep-retry.admit.v1:"+batchID.String()+":"+previousAttemptID))
}

// CollectionSepRetryIntent binds the original accepted batch to its current
// FC technical predecessor and explicit customer consent.
type CollectionSepRetryIntent struct {
	BatchID                  uuid.UUID
	CustomerID               model.CustomerID
	ExternalCustomerID       model.ExternalCustomerID
	CollectionPaymentID      string
	SnapshotRevision         int64
	PreviousPaymentIntentID  string
	PreviousPaymentAttemptID string
	AmountMinor              uint64
	Currency                 model.Currency
	Consent                  model.SepRetryConsent
}

// ValidatePredecessor checks local ownership and the observed FC identity. It
// intentionally does not use the observation's aggregate revision or declare
// provider finality. Actual retry eligibility is FC-owned.
func (i CollectionSepRetryIntent) ValidatePredecessor(row repo.RepaymentBatchRow, observed extcollection.Result) error {
	const op = "commandreceipt.CollectionSepRetryIntent.ValidatePredecessor"

	if err := i.Consent.Validate(); err != nil {
		return cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	if i.BatchID == uuid.Nil || i.BatchID != row.ID || i.BatchID != observed.SourceID ||
		i.CustomerID.IsZero() || i.CustomerID != row.CustomerID ||
		i.ExternalCustomerID.IsZero() || i.ExternalCustomerID != row.ExternalCustomerID ||
		!matchesNonemptyReference(row.FinancialCollectionPaymentID, i.CollectionPaymentID) ||
		i.CollectionPaymentID != observed.CollectionPaymentID ||
		i.SnapshotRevision < 1 || i.SnapshotRevision != row.SnapshotRevision || i.SnapshotRevision != observed.SnapshotRevision ||
		i.PreviousPaymentIntentID == "" || i.PreviousPaymentIntentID != observed.PaymentIntentID ||
		i.PreviousPaymentAttemptID == "" || i.PreviousPaymentAttemptID != observed.PaymentAttemptID ||
		i.AmountMinor == 0 || i.AmountMinor != row.TotalAmountMinor || !i.Currency.IsValid() || i.Currency != row.Currency ||
		i.Consent.OperationID != CollectionSepRetryAdmissionCommandID(i.BatchID, i.PreviousPaymentAttemptID) {
		return cerr.IdempotencyConflict(fmt.Errorf("%s: retry command does not match the accepted collection predecessor", op))
	}

	return nil
}

// CollectionSepRetryPrerequisite binds a replacement to the previously
// committed, unconsumed admission in the existing command journal. A new
// replacement still requires the external FC consumption fence.
func CollectionSepRetryPrerequisite(intent CollectionSepRetryIntent, admissionID string) ExecutionPrerequisite {
	return ExecutionPrerequisite{
		CommandID: CollectionSepRetryAdmissionCommandID(intent.BatchID, intent.PreviousPaymentAttemptID),
		Operation: CollectionSepRetryAdmissionOperation,
		Validate: func(row repo.FinancialCommandExecution) error {
			const op = "commandreceipt.CollectionSepRetryPrerequisite"

			var stored CollectionSepRetryIntent
			err := json.Unmarshal(row.ImmutableInput, &stored)
			if err != nil {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: decode immutable admission input: %w", op, err))
			}

			fingerprint, err := Fingerprint(intent)
			if err != nil {
				return err
			}

			if stored != intent || row.Fingerprint != fingerprint ||
				intent.Consent.OperationID != row.CommandID || intent.BatchID == uuid.Nil {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: admission does not belong to the original collection command", op))
			}

			var admission extcollection.SepRetryAdmission
			err = json.Unmarshal(row.Result, &admission)
			if err != nil {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: decode admission result: %w", op, err))
			}

			if err := admission.ValidateScope(intent.CollectionPaymentID, intent.SnapshotRevision, intent.PreviousPaymentIntentID,
				intent.PreviousPaymentAttemptID, intent.Consent.Mode); err != nil {
				return cerr.Conflict(fmt.Errorf("%s: invalid authoritative admission: %w", op, err))
			}

			if admission.ID != admissionID || admission.Status != model.SepRetryRecordedUnconsumed {
				return cerr.Conflict(fmt.Errorf("%s: admission is not the expected unconsumed grant", op))
			}

			return nil
		},
	}
}
