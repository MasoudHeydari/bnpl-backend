package repaymentbatchuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// SepRetrySelection identifies the observed predecessor without publishing an
// FC identifier. Only a fresh affirmative instruction can request admission.
type SepRetrySelection struct {
	SelectionID       uuid.UUID
	Mode              model.SepRetryMode
	DisclosureVersion string
	Confirmed         bool
}

func (s SepRetrySelection) validate() error {
	if s.SelectionID == uuid.Nil || !s.Confirmed || s.Mode.DisclosureVersion() == "" ||
		s.DisclosureVersion != s.Mode.DisclosureVersion() {
		return cerr.InvalidArgument(fmt.Errorf("exact collection predecessor and affirmative SEP disclosure required"))
	}
	return nil
}

// CollectionRetrySelectionID identifies a predecessor for disclosure, not
// eligibility or an admission grant. FC alone determines retry authority.
func CollectionRetrySelectionID(result extcollection.Result) uuid.UUID {
	if result.SourceID == uuid.Nil || result.PaymentAttemptID == "" || result.PaymentIntentID == "" ||
		collectionPositiveEvidence(result) || result.Status == extcollection.Released ||
		result.ProviderOutcome == extcollection.ProviderReversed {
		return uuid.Nil
	}
	return commandreceipt.CollectionSepRetrySelectionID(result.SourceID, result.PaymentAttemptID)
}

func collectionPositiveEvidence(result extcollection.Result) bool {
	return result.HasReversalEvidence() || result.ProviderOutcome == extcollection.ProviderSucceeded ||
		result.ProviderPaidAt != nil || result.PostedAt != nil ||
		result.ReceiptFirstAccounting != nil || result.PostingOutcome != extcollection.NotPosted ||
		len(result.PostedAllocations) > 0 ||
		(result.SepRetryLineage != nil && result.SepRetryLineage.PredecessorCollected)
}

// RetryForCustomer explicitly authorizes exact admission and replacement
// operations. The FC handles in their receipts are technical evidence only.
func (uc *UseCase) RetryForCustomer(ctx context.Context, subject model.ExternalSubjectID, id uuid.UUID,
	key string, selection SepRetrySelection, urls extcollection.ReturnURLs) (extcollection.Result, error) {
	if err := selection.validate(); err != nil {
		return extcollection.Result{}, err
	}
	if key == "" || len(key) > 256 || !urls.IsComplete() {
		return extcollection.Result{}, cerr.InvalidArgument(fmt.Errorf("collection retry requires command idempotency and return URLs"))
	}
	row, err := uc.RequireCustomerBatch(ctx, subject, id)
	if err != nil {
		return extcollection.Result{}, err
	}
	initial, err := createCommandFromRow(row)
	if err != nil || initial.Provider != "sep" {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("collection predecessor is not a durable SEP payment"))
	}
	if initial.URLs != urls {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("replacement return destinations differ from initial collection create"))
	}
	commandID := commandreceipt.CollectionSepRetryAdmissionCommandID(selection.SelectionID, key)
	prior, found, err := uc.collectionExecution(ctx, commandID)
	if err != nil {
		return extcollection.Result{}, err
	}

	var intent commandreceipt.CollectionSepRetryIntent
	if found {
		if prior.Operation != commandreceipt.CollectionSepRetryAdmissionOperation ||
			json.Unmarshal(prior.ImmutableInput, &intent) != nil {
			return extcollection.Result{}, cerr.IdempotencyConflict(fmt.Errorf("collection retry command identity differs"))
		}
		if intent.BuyerSubjectID != subject || intent.SelectionID != selection.SelectionID ||
			intent.ClientKey != key || intent.Consent.Mode != selection.Mode ||
			intent.Consent.DisclosureVersion != selection.DisclosureVersion || intent.BatchID != row.ID {
			return extcollection.Result{}, cerr.IdempotencyConflict(fmt.Errorf("collection retry command differs from original authorization"))
		}
		if err := validateCollectionRetryLocal(row, intent); err != nil {
			return extcollection.Result{}, err
		}
	} else {
		if row.FinancialCollectionPaymentID == nil {
			return extcollection.Result{}, cerr.Conflict(fmt.Errorf("collection is not accepted"))
		}
		observed, err := uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
		if err != nil {
			return extcollection.Result{}, err
		}
		row, err = uc.observeStatus(ctx, row, observed)
		if err != nil {
			return extcollection.Result{}, err
		}
		if isCollectionReversalReview(row) || CollectionRetrySelectionID(observed) != selection.SelectionID || row.SnapshotFingerprint == nil {
			return extcollection.Result{}, cerr.Conflict(fmt.Errorf("collection retry selection is no longer current"))
		}
		intent = commandreceipt.CollectionSepRetryIntent{
			BatchID: row.ID, BuyerSubjectID: subject, ClientKey: key,
			SelectionID: selection.SelectionID, DisclosureText: commandreceipt.CheckoutSepRetryDisclosure(selection.Mode),
			SnapshotFingerprint: *row.SnapshotFingerprint, CustomerID: row.CustomerID,
			ExternalCustomerID: row.ExternalCustomerID, CollectionPaymentID: observed.CollectionPaymentID,
			SnapshotRevision: observed.SnapshotRevision, PreviousPaymentIntentID: observed.PaymentIntentID,
			PreviousPaymentAttemptID: observed.PaymentAttemptID, AmountMinor: row.TotalAmountMinor, Currency: row.Currency,
			Consent: model.SepRetryConsent{
				OperationID: commandID, Mode: selection.Mode, DisclosureVersion: selection.DisclosureVersion, Confirmed: selection.Confirmed,
			},
		}
		intent.Consent.EvidenceSHA256, err = commandreceipt.Fingerprint(intent)
		if err != nil {
			return extcollection.Result{}, err
		}
		if err := intent.ValidatePredecessor(row, observed); err != nil {
			return extcollection.Result{}, err
		}
	}
	admission, err := uc.runCollectionSepAdmission(ctx, intent, true)
	if err != nil {
		return extcollection.Result{}, errors.Join(err, uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil))
	}
	if admission.Status == model.SepRetryRecordedUnconsumed {
		command := collectionReplacementCommand(intent, admission.ID, urls)
		if _, err := uc.runCollectionSepReplacement(ctx, command, true); err != nil {
			return extcollection.Result{}, errors.Join(err, uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil))
		}
	}
	// Grant and replacement receipt do not imply any financial success.
	result, err := uc.Reconcile(ctx, row.ID)
	if err != nil {
		result.PaymentLink = ""
		return result, err
	}

	if result.CollectionPaymentID != "" {
		return uc.customerActionResult(ctx, id, result)
	}
	// An exact authorized replay after local terminal application may still
	// return historical FC evidence, but must never restart the collection.
	result, err = uc.financial.GetByID(ctx, intent.CollectionPaymentID)
	if err != nil {
		return extcollection.Result{}, err
	}
	if _, err := uc.observeStatus(ctx, row, result); err != nil {
		return extcollection.Result{}, err
	}
	result.PaymentLink = ""
	return result, nil
}

func validateCollectionRetryLocal(row repo.RepaymentBatchRow, intent commandreceipt.CollectionSepRetryIntent) error {
	identity := extcollection.Result{
		SourceID: intent.BatchID, CollectionPaymentID: intent.CollectionPaymentID, SnapshotRevision: intent.SnapshotRevision,
		PaymentIntentID: intent.PreviousPaymentIntentID, PaymentAttemptID: intent.PreviousPaymentAttemptID,
	}
	return intent.ValidatePredecessor(row, identity)
}

func (uc *UseCase) collectionExecution(ctx context.Context, id uuid.UUID) (repo.FinancialCommandExecution, bool, error) {
	var row repo.FinancialCommandExecution
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			row, err = uc.executions.Lock(ctx, tx, id)
			return err
		})
	})
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return row, false, nil
	}
	return row, err == nil, err
}
