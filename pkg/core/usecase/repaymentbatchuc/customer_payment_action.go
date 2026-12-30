package repaymentbatchuc

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// customerPaymentAction is the shared fail-closed projection for a browser
// action. It is not a new financial authorization. A valid FC link is exposed
// only while the exact current accepted snapshot and attempt remain usable.
func customerPaymentAction(row repo.RepaymentBatchRow, result extcollection.Result, now time.Time) string {
	switch row.Status {
	case model.StartingRepaymentBatchStatus, model.RequiresActionRepaymentBatchStatus, model.ReconcilingRepaymentBatchStatus:
	default:
		return ""
	}

	if row.StartIdempotencyKey == nil || row.SnapshotExpiresAt == nil || !now.Before(*row.SnapshotExpiresAt) ||
		row.FinancialCollectionPaymentID == nil || validateCollectionSnapshotIdentity(row, result) != nil ||
		validateAggregateObservation(row, result) != nil || result.Status != extcollection.RequiresCustomerAction ||
		result.ProviderOutcome != extcollection.ProviderPending || collectionPositiveEvidence(result) ||
		result.PaymentIntentID == "" || result.PaymentAttemptID == "" || result.PaymentSessionID == "" {
		return ""
	}

	if row.LastReasonCode != nil && strings.Contains(*row.LastReasonCode, "permanent_conflict") {
		return ""
	}

	if lineage := result.SepRetryLineage; lineage != nil {
		if lineage.ReplacementPaymentIntentID != nil || lineage.ReplacementPaymentAttemptID != nil {
			if lineage.ReplacementPaymentIntentID == nil || lineage.ReplacementPaymentAttemptID == nil ||
				*lineage.ReplacementPaymentIntentID != result.PaymentIntentID || *lineage.ReplacementPaymentAttemptID != result.PaymentAttemptID {
				return ""
			}
		}
	}

	link, err := url.Parse(result.PaymentLink)
	if err != nil || link.Host == "" || (link.Scheme != "https" && link.Scheme != "http") || link.User != nil {
		return ""
	}

	return result.PaymentLink
}

// customerActionResult re-reads the local fence after a remote observation or
// mutation. No cached or guessed URL is ever returned on an unavailable fence.
func (uc *UseCase) customerActionResult(ctx context.Context, id uuid.UUID, result extcollection.Result) (extcollection.Result, error) {
	row, err := uc.load(ctx, id)
	if err != nil {
		result.PaymentLink = ""
		return result, err
	}

	result.PaymentLink = customerPaymentAction(row, result, uc.now())
	return result, nil
}
