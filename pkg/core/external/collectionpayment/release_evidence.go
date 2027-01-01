package collectionpayment

import (
	"fmt"
)

// ValidateReleaseEvidence accepts only Financial Core's authoritative
// retirement receipt. A historical bound operation retains all three
// technical handles and requires a covered V22 no-dispatch/token reason.
// Failed, expired, unknown, or partially populated evidence is not release.
func (r Result) ValidateReleaseEvidence() error {
	const op = "collectionpayment.Result.ValidateReleaseEvidence"
	if r.Status != Released || r.ProviderOutcome != ProviderNotStarted || r.PostingOutcome != NotPosted ||
		r.ReservationReleasedAt == nil || r.ReservationReleasedAt.IsZero() ||
		r.PaymentLink != "" || r.ProviderPaidAt != nil || r.PostedAt != nil ||
		len(r.PostedAllocations) != 0 || r.HasReversalEvidence() ||
		r.ReceiptFirstAccounting != nil || r.SepRetryLineage != nil {
		return fmt.Errorf("%s: incomplete or conflicting release evidence", op)
	}

	if r.PaymentIntentID == "" && r.PaymentAttemptID == "" && r.PaymentSessionID == "" {
		// Historical unbound snapshots can be retired by FC after exclusion
		// of all payment and accounting history. The caller does not retire them.
		return nil
	}
	if !validUUID(r.PaymentIntentID) || !validUUID(r.PaymentAttemptID) || !validUUID(r.PaymentSessionID) {
		return fmt.Errorf("%s: incomplete historical payment handles", op)
	}
	switch r.ReasonCode {
	case "collection_never_dispatched", "collection_token_not_sent", "collection_token_rejected":
		return nil
	default:
		return fmt.Errorf("%s: bound release is not covered by authoritative V22 reason", op)
	}
}
