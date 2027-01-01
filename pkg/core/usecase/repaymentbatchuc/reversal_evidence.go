package repaymentbatchuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	collectionReversalReviewReason   = "collection_reversal_pending_review"
	collectionReversalConflictReason = "collection_reversal_evidence_conflict"
)

// errDurableCollectionReversalConflict identifies an immutable contradiction
// recorded in the reversal transaction, not a generic reconciliation conflict.
var errDurableCollectionReversalConflict = errors.New("durable collection reversal evidence conflict")

func isCollectionReversalReview(row repo.RepaymentBatchRow) bool {
	if row.LastReasonCode == nil {
		return false
	}

	return *row.LastReasonCode == collectionReversalReviewReason || *row.LastReasonCode == collectionReversalConflictReason
}

// collectionReversalObservations stores aggregate evidence once and each bank
// reversal separately. Do not copy the payment URL into operational history.
func collectionReversalObservations(row repo.RepaymentBatchRow, result extcollection.Result) ([]repo.RepaymentBatchReversalObservation, error) {
	const op = "repaymentbatchuc.collectionReversalObservations"
	allocations := append([]extcollection.PostedAllocation(nil), result.PostedAllocations...)
	sort.Slice(allocations, func(i, j int) bool {
		return allocations[i].AllocationID.String() < allocations[j].AllocationID.String()
	})
	aggregate := struct {
		CollectionPaymentID    string                                `json:"collection_payment_id"`
		SnapshotRevision       int64                                 `json:"snapshot_revision"`
		ReasonCode             string                                `json:"reason_code"`
		Status                 extcollection.CollectionStatus        `json:"status"`
		ProviderOutcome        extcollection.ProviderOutcome         `json:"provider_outcome"`
		PostingOutcome         extcollection.PostingOutcome          `json:"posting_outcome"`
		PaymentIntentID        string                                `json:"payment_intent_id"`
		PaymentAttemptID       string                                `json:"payment_attempt_id"`
		ProviderPaidAt         *time.Time                            `json:"provider_paid_at"`
		PostedAt               *time.Time                            `json:"posted_at"`
		PostedAllocations      []extcollection.PostedAllocation      `json:"posted_allocations"`
		ReceiptFirstAccounting *extcollection.ReceiptFirstAccounting `json:"receipt_first_accounting"`
		SepRetryLineage        *extcollection.SepRetryLineage        `json:"sep_retry_lineage"`
	}{
		CollectionPaymentID: result.CollectionPaymentID, SnapshotRevision: result.SnapshotRevision, ReasonCode: result.ReasonCode,
		Status: result.Status, ProviderOutcome: result.ProviderOutcome, PostingOutcome: result.PostingOutcome,
		PaymentIntentID: result.PaymentIntentID, PaymentAttemptID: result.PaymentAttemptID,
		ProviderPaidAt: result.ProviderPaidAt, PostedAt: result.PostedAt, PostedAllocations: allocations,
		ReceiptFirstAccounting: result.ReceiptFirstAccounting, SepRetryLineage: result.SepRetryLineage,
	}
	raw, err := json.Marshal(aggregate)
	if err != nil {
		return nil, fmt.Errorf("%s: encode aggregate evidence: %w", op, err)
	}

	digest, err := commandreceipt.Fingerprint(json.RawMessage(raw))
	if err != nil {
		return nil, err
	}

	observations := []repo.RepaymentBatchReversalObservation{{EvidenceFingerprint: digest, Evidence: raw}}
	for _, reversal := range result.BankReversals {
		if err := reversal.Validate(row.Currency); err != nil {
			return nil, err
		}

		// A new evidence reference or provider occurrence time may refine the
		// observation. The actual reversal ID, original attempt and money
		// must not change. Keep contradictory observations rather than replacing.
		identityDigest, err := commandreceipt.Fingerprint(struct {
			ReversalID       string
			PaymentAttemptID string
			AmountMinor      uint64
			Currency         model.Currency
		}{
			ReversalID: reversal.ReversalID, PaymentAttemptID: reversal.PaymentAttemptID,
			AmountMinor: reversal.AmountMinor, Currency: reversal.Currency,
		})
		if err != nil {
			return nil, err
		}

		raw, err := json.Marshal(reversal)
		if err != nil {
			return nil, fmt.Errorf("%s: encode reversal evidence: %w", op, err)
		}

		digest, err := commandreceipt.Fingerprint(json.RawMessage(raw))
		if err != nil {
			return nil, err
		}

		id := reversal.ReversalID
		observations = append(observations, repo.RepaymentBatchReversalObservation{
			ReversalID: &id, IdentityFingerprint: &identityDigest, EvidenceFingerprint: digest, Evidence: raw,
		})
	}

	return observations, nil
}

// recordCollectionReversal uses the already locked batch and original immutable
// accepted snapshot. Its semantic error is returned only AFTER commit; database
// failures must roll back both evidence and aggregate observation together.
func (uc *UseCase) recordCollectionReversal(
	ctx context.Context,
	q repo.RepaymentBatchTxQueryer,
	row repo.RepaymentBatchRow,
	result extcollection.Result,
) (repo.RepaymentBatchRow, error, error) {
	const op = "repaymentbatchuc.UseCase.recordCollectionReversal"
	if result.AggregateRevision < 1 {
		return row, nil, validateAggregateObservation(row, result)
	}

	observations, err := collectionReversalObservations(row, result)
	if err != nil {
		return row, nil, err
	}

	identityConflict, err := q.RecordReversalObservations(
		ctx,
		row.ID,
		result.AggregateRevision,
		observations,
		uc.now(),
	)
	if err != nil {
		return row, nil, err
	}

	var evidenceConflict error
	if identityConflict {
		evidenceConflict = cerr.Conflict(fmt.Errorf("%s: %w: reversal identity differs", op, errReconciliationEvidenceConflict))
	}

	if row.Status == model.PostedRepaymentBatchStatus {
		// Current reversal status cannot authorize a new posting. Validate only
		// the historical accounting facts against the durable original receipt.
		plan, err := planFromRow(row)
		if err != nil {
			return row, nil, err
		}

		if err := extcollection.VerifyHistoricalPostedAllocations(plan, result); err != nil {
			evidenceConflict = errors.Join(evidenceConflict, cerr.Conflict(fmt.Errorf("%s: %w: original posting evidence: %w", op, errReconciliationEvidenceConflict, err)))
		} else {
			evidence, err := historicalCollectionSettlementEvidence(result)
			if err != nil {
				return row, nil, err
			}

			err = q.VerifySettlementEvidence(
				ctx,
				row.ID,
				result.CollectionPaymentID,
				result.SnapshotRevision,
				plan.Currency,
				plan.TotalMinor,
				*result.PostedAt,
				evidence,
			)
			if err != nil {
				if !errors.Is(err, repo.ErrRepaymentBatchSettlementEvidenceMismatch) && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return row, nil, err
				}

				evidenceConflict = errors.Join(evidenceConflict, cerr.Conflict(fmt.Errorf("%s: %w: %w", op, errReconciliationEvidenceConflict, err)))
			}
		}
	}

	// The aggregate revision is monotonic, but a late valid reversal detail is
	// recorded as evidence instead of being lost behind the revision fence.
	stale := validateAggregateObservation(row, result)
	if result.AggregateRevision > row.LastAggregateRevision {
		observed, err := q.ObserveAggregate(
			ctx,
			row.ID,
			row.Version,
			result.AggregateRevision,
			true,
			uc.now(),
		)
		if err != nil {
			return row, nil, err
		}

		row = observed
	}

	next := row.Status
	if !next.IsTerminal() {
		// Retain original claims while this collection is reviewed. Do not
		// reopen a posted/failed/released/expired economic orchestration state.
		next = model.ManualReviewRepaymentBatchStatus
	}

	reason := collectionReversalReviewReason
	if evidenceConflict != nil || (row.LastReasonCode != nil && *row.LastReasonCode == collectionReversalConflictReason) {
		reason = collectionReversalConflictReason
	}

	if row.LastReasonCode != nil && *row.LastReasonCode == "financial_evidence_conflict" {
		// Existing original settlement conflict remains unresolved as well.
		reason = *row.LastReasonCode
	}

	if next != row.Status || row.LastReasonCode == nil || *row.LastReasonCode != reason || row.NextReconciliationAt != nil {
		row, err = q.Advance(
			ctx,
			row.ID,
			row.Version,
			next,
			row.FinancialCollectionPaymentID,
			row.SnapshotRevision,
			nil,
			&reason,
			uc.now(),
			true,
		)
		if err != nil {
			return row, nil, err
		}
	}

	// This marker is only returned to callers after the transaction that
	// recorded the contradictory evidence has successfully committed.
	if evidenceConflict != nil {
		evidenceConflict = cerr.Conflict(errors.Join(errDurableCollectionReversalConflict, evidenceConflict))
	}

	return row, errors.Join(stale, evidenceConflict), nil
}
