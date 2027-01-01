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
const CollectionSepRetryReplacementOperation = "collection.sep_retry.replace"

// CollectionSepRetrySelectionID is a BNPL-owned opaque selector, not a Financial handle.
func CollectionSepRetrySelectionID(batchID uuid.UUID, previousAttemptID string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.collection.sep-retry.admit.v1:"+batchID.String()+":"+previousAttemptID))
}

// CollectionSepRetryAdmissionCommandID binds a fresh explicit buyer command
// to the immutable predecessor selection.
func CollectionSepRetryAdmissionCommandID(selectionID uuid.UUID, key string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.collection.sep-retry.command.v1:"+selectionID.String()+":"+key))
}

func CollectionSepRetryReplacementCommandID(admissionID string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.collection.sep-retry.replace.v1:"+admissionID))
}

// CollectionSepRetryIntent binds the original accepted batch to its current
// FC technical predecessor and explicit customer consent.
type CollectionSepRetryIntent struct {
	BatchID                  uuid.UUID
	BuyerSubjectID           model.ExternalSubjectID
	ClientKey                string
	SelectionID              uuid.UUID
	DisclosureText           string
	SnapshotFingerprint      string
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
		i.SelectionID != CollectionSepRetrySelectionID(i.BatchID, i.PreviousPaymentAttemptID) ||
		i.Consent.OperationID != CollectionSepRetryAdmissionCommandID(i.SelectionID, i.ClientKey) ||
		i.BuyerSubjectID.IsZero() || i.ClientKey == "" || len(i.ClientKey) > 256 ||
		i.DisclosureText != CheckoutSepRetryDisclosure(i.Consent.Mode) ||
		row.SnapshotFingerprint == nil || *row.SnapshotFingerprint != i.SnapshotFingerprint {
		return cerr.IdempotencyConflict(fmt.Errorf("%s: retry command does not match the accepted collection predecessor", op))
	}

	proof := i.Consent.EvidenceSHA256
	i.Consent.EvidenceSHA256 = ""
	expected, err := Fingerprint(i)
	if err != nil || expected != proof {
		return cerr.Conflict(fmt.Errorf("%s: explicit buyer consent evidence changed", op))
	}
	return nil
}

// CollectionSepRetryPrerequisite binds a replacement to the previously
// committed, unconsumed admission in the existing command journal. A new
// replacement still requires the external FC consumption fence.
func CollectionSepRetryPrerequisite(intent CollectionSepRetryIntent, admissionID string) ExecutionPrerequisite {
	return ExecutionPrerequisite{
		CommandID: intent.Consent.OperationID,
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
