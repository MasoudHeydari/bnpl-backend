package repaymentbatchuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type collectionReplacementIntent struct {
	BatchID   uuid.UUID
	Admission commandreceipt.CollectionSepRetryIntent
	Request   extcollection.StartSepReplacementInput
}

func collectionReplacementCommand(intent commandreceipt.CollectionSepRetryIntent, admissionID string, urls extcollection.ReturnURLs) collectionReplacementIntent {
	return collectionReplacementIntent{
		BatchID:   intent.BatchID,
		Admission: intent,
		Request: extcollection.StartSepReplacementInput{
			ReleaseInput: extcollection.ReleaseInput{CollectionPaymentID: intent.CollectionPaymentID, SnapshotRevision: intent.SnapshotRevision},
			AdmissionID:  admissionID, PreviousPaymentIntentID: intent.PreviousPaymentIntentID,
			PreviousPaymentAttemptID: intent.PreviousPaymentAttemptID, Mode: intent.Consent.Mode,
			IdempotencyKey: commandreceipt.CollectionSepRetryReplacementCommandID(admissionID).String(), ProviderCode: "sep", URLs: urls,
		},
	}
}

func collectionDispatchRejectionKey(generation int64) string {
	return "collection_sep_dispatch_rejection_" + strconv.FormatInt(generation, 10)
}

func collectionDispatchRejection(row repo.FinancialCommandExecution, generation int64) string {
	var facts map[string]json.RawMessage
	if json.Unmarshal(row.Evidence, &facts) != nil {
		return ""
	}
	var reason string
	_ = json.Unmarshal(facts[collectionDispatchRejectionKey(generation)], &reason)
	return reason
}

func collectionRejectionEvidence(generation int64, err error) map[string]any {
	var failure *extcollection.SepRetryFailure
	var classified *extcheckout.ClassifiedFailure
	if generation < 1 || !errors.As(err, &failure) || failure == nil ||
		!errors.As(err, &classified) || classified == nil || classified.Class.AllowsAutomaticRetry() {
		return nil
	}
	switch failure.Reason {
	case "financial.collection_sep_retry.invalid_request", "financial.collection_sep_retry.not_enabled",
		"financial.collection_sep_retry.risk_policy_disabled", "financial.collection_sep_retry.not_eligible",
		"financial.collection_sep_retry.not_found", "financial.collection_sep_retry.operation_conflict":
		return map[string]any{collectionDispatchRejectionKey(generation): failure.Reason}
	default:
		return nil
	}
}

func collectionReevaluationPermitted(row repo.FinancialCommandExecution) bool {
	if row.HasFinancialConflict() || row.Status == repo.FinancialCommandSucceeded || row.Generation < 1 || row.LeaseToken != nil {
		return false
	}
	switch collectionDispatchRejection(row, row.Generation) {
	case "financial.collection_sep_retry.not_enabled", "financial.collection_sep_retry.risk_policy_disabled", "financial.collection_sep_retry.not_eligible":
		return true
	default:
		return false
	}
}

func collectionDispatchPreviouslyAuthorized(row repo.FinancialCommandExecution, generation int64) bool {
	if generation < 1 {
		return false
	}
	var tokens map[string]json.RawMessage
	if json.Unmarshal(row.DispatchTokens, &tokens) != nil {
		return false
	}
	return len(tokens[strconv.FormatInt(generation, 10)]) > 0
}

// collectionNewAuthority checks the latest FC evidence outside the locking
// transaction. FC repeats its positive-receipt fence atomically on dispatch.
func (uc *UseCase) collectionNewAuthority(ctx context.Context, intent commandreceipt.CollectionSepRetryIntent) error {
	row, err := uc.load(ctx, intent.BatchID)
	if err != nil {
		return err
	}
	if row.FinancialCollectionPaymentID == nil {
		return cerr.Conflict(fmt.Errorf("collection is not accepted"))
	}
	result, err := uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
	if err != nil {
		return err
	}
	row, err = uc.observeStatus(ctx, row, result)
	if err != nil {
		return err
	}
	if isCollectionReversalReview(row) || collectionPositiveEvidence(result) || result.Status == extcollection.Released ||
		result.ProviderOutcome == extcollection.ProviderReversed {
		return cerr.Conflict(fmt.Errorf("collection already has positive or terminal financial evidence"))
	}
	return intent.ValidatePredecessor(row, result)
}

func (uc *UseCase) requireCollectionDispatch(ctx context.Context, tx repo.Tx, commandID uuid.UUID,
	intent commandreceipt.CollectionSepRetryIntent, allowNew bool, checkCompeting bool) (int64, error) {
	execution, err := uc.executions.Lock(ctx, tx, commandID)
	if err != nil {
		return 0, err
	}
	generation := execution.Generation
	batchesQ := uc.batches.Tx(tx)
	row, err := batchesQ.LockByID(ctx, intent.BatchID)
	if err != nil {
		return generation, err
	}
	if err := validateCollectionRetryLocal(row, intent); err != nil {
		return generation, err
	}
	if generation > 1 && collectionDispatchPreviouslyAuthorized(execution, generation-1) {
		if collectionDispatchRejection(execution, generation-1) != "" {
			return generation, cerr.Conflict(fmt.Errorf("previous explicit collection command was refused by FC"))
		}
		// Historical exact recovery cannot create another operation.
		return generation, nil
	}
	if !allowNew || row.Status.IsTerminal() || row.Status == model.ManualReviewRepaymentBatchStatus ||
		row.SnapshotExpiresAt == nil || !uc.now().Before(*row.SnapshotExpiresAt) {
		return generation, cerr.Conflict(fmt.Errorf("new collection retry is not currently authorized"))
	}
	initial, err := createCommandFromRow(row)
	if err != nil || initial.Provider != "sep" {
		return generation, cerr.Conflict(fmt.Errorf("collection predecessor is not a durable SEP payment"))
	}
	customerQ := uc.customer.Tx(tx)
	profile, err := customerQ.LockByID(ctx, row.CustomerID)
	if err != nil {
		return generation, err
	}
	if !profile.IsActive() || profile.ExternalSubjectID != intent.BuyerSubjectID || profile.ExternalCustomerID != row.ExternalCustomerID {
		return generation, cerr.Conflict(fmt.Errorf("collection buyer is no longer authorized"))
	}
	if checkCompeting {
		history, err := uc.executions.ListCollectionSepExecutions(ctx, tx, row.ID)
		if err != nil {
			return generation, err
		}
		for _, prior := range history {
			if prior.CommandID == commandID || prior.Operation != commandreceipt.CollectionSepRetryAdmissionOperation {
				continue
			}
			var previous commandreceipt.CollectionSepRetryIntent
			if json.Unmarshal(prior.ImmutableInput, &previous) != nil {
				return generation, cerr.Conflict(fmt.Errorf("collection retry history is invalid"))
			}
			if previous.PreviousPaymentAttemptID == intent.PreviousPaymentAttemptID && !collectionReevaluationPermitted(prior) {
				return generation, cerr.Conflict(fmt.Errorf("a different collection retry command owns this predecessor"))
			}
		}
	}
	return generation, nil
}

func (uc *UseCase) preflightCollectionCommand(ctx context.Context, id uuid.UUID, intent commandreceipt.CollectionSepRetryIntent, allowNew bool) error {
	prior, found, err := uc.collectionExecution(ctx, id)
	if err != nil {
		return err
	}
	if found && (prior.Status == repo.FinancialCommandSucceeded || collectionDispatchPreviouslyAuthorized(prior, prior.Generation)) {
		return nil
	}
	if !allowNew {
		return cerr.Conflict(fmt.Errorf("recovery cannot authorize a new collection command"))
	}
	return uc.collectionNewAuthority(ctx, intent)
}

func (uc *UseCase) runCollectionSepAdmission(ctx context.Context, intent commandreceipt.CollectionSepRetryIntent, allowNew bool) (extcollection.SepRetryAdmission, error) {
	input := extcollection.AdmitSepRetryInput{
		ReleaseInput:            extcollection.ReleaseInput{CollectionPaymentID: intent.CollectionPaymentID, SnapshotRevision: intent.SnapshotRevision},
		PreviousPaymentIntentID: intent.PreviousPaymentIntentID, PreviousPaymentAttemptID: intent.PreviousPaymentAttemptID,
		Consent: intent.Consent,
	}
	if err := input.Validate(); err != nil {
		return extcollection.SepRetryAdmission{}, err
	}
	id := intent.Consent.OperationID
	if err := uc.preflightCollectionCommand(ctx, id, intent, allowNew); err != nil {
		return extcollection.SepRetryAdmission{}, err
	}
	var generation int64
	var sendErr error
	return commandreceipt.RunExclusiveWithEvidence(ctx, uc.pool, uc.executions, commandreceipt.ExecutionRequest{
		CommandID: id, Operation: commandreceipt.CollectionSepRetryAdmissionOperation, Intent: intent,
		Policy: commandreceipt.ReplayExactIdempotent, Clock: uc.clock, Lease: 2 * time.Minute,
		MaxDispatches: model.MaxFinancialSessionCreateAttempts,
		BindDispatch: func(ctx context.Context, tx repo.Tx) error {
			var err error
			generation, err = uc.requireCollectionDispatch(ctx, tx, id, intent, allowNew, true)
			return err
		},
	}, func(ctx context.Context) (extcollection.SepRetryAdmission, error) {
		receipt, err := uc.financial.AdmitCollectionSepRetry(ctx, input)
		sendErr = err
		if err != nil {
			return extcollection.SepRetryAdmission{}, err
		}
		if err := receipt.ValidateScope(intent.CollectionPaymentID, intent.SnapshotRevision, intent.PreviousPaymentIntentID,
			intent.PreviousPaymentAttemptID, intent.Consent.Mode); err != nil {
			return extcollection.SepRetryAdmission{}, err
		}
		return receipt, nil
	}, func(extcollection.SepRetryAdmission) map[string]any {
		return collectionRejectionEvidence(generation, sendErr)
	})
}

func (uc *UseCase) runCollectionSepReplacement(ctx context.Context, command collectionReplacementIntent, allowNew bool) (extcollection.ReplacementReceipt, error) {
	input, intent := command.Request, command.Admission
	if err := input.Validate(); err != nil {
		return extcollection.ReplacementReceipt{}, err
	}
	if command != collectionReplacementCommand(intent, input.AdmissionID, input.URLs) {
		return extcollection.ReplacementReceipt{}, cerr.IdempotencyConflict(fmt.Errorf("replacement differs from original collection admission"))
	}
	id := commandreceipt.CollectionSepRetryReplacementCommandID(input.AdmissionID)
	if err := uc.preflightCollectionCommand(ctx, id, intent, allowNew); err != nil {
		return extcollection.ReplacementReceipt{}, err
	}
	var generation int64
	var sendErr error
	return commandreceipt.RunExclusiveWithEvidence(ctx, uc.pool, uc.executions, commandreceipt.ExecutionRequest{
		CommandID: id, Operation: commandreceipt.CollectionSepRetryReplacementOperation, Intent: command,
		Policy: commandreceipt.ReplayExactIdempotent, Clock: uc.clock, Lease: 2 * time.Minute,
		MaxDispatches: model.MaxFinancialSessionCreateAttempts,
		Prerequisites: []commandreceipt.ExecutionPrerequisite{commandreceipt.CollectionSepRetryPrerequisite(intent, input.AdmissionID)},
		BindDispatch: func(ctx context.Context, tx repo.Tx) error {
			var err error
			generation, err = uc.requireCollectionDispatch(ctx, tx, id, intent, allowNew, false)
			if err != nil {
				return err
			}
			batchesQ := uc.batches.Tx(tx)
			row, err := batchesQ.GetByID(ctx, intent.BatchID)
			if err != nil {
				return err
			}
			original, err := createCommandFromRow(row)
			if err != nil || original.URLs != input.URLs {
				return cerr.Conflict(fmt.Errorf("replacement return destinations differ from initial collection create"))
			}
			return nil
		},
	}, func(ctx context.Context) (extcollection.ReplacementReceipt, error) {
		receipt, err := uc.financial.StartCollectionSepReplacement(ctx, input)
		sendErr = err
		if err != nil {
			return extcollection.ReplacementReceipt{}, err
		}
		if err := receipt.Validate(input); err != nil {
			return extcollection.ReplacementReceipt{}, err
		}
		return receipt, nil
	}, func(extcollection.ReplacementReceipt) map[string]any {
		return collectionRejectionEvidence(generation, sendErr)
	})
}
