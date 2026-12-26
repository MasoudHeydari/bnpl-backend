package merchantsettlementuc

import (
	"time"

	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
)

// payoutObservationDisposition separates provider facts from local decisions.
// A conflicting or unorderable observation must be preserved for review, not
// used to send another payout or replace the last authoritative result.
type payoutObservationDisposition string

const (
	payoutObservationAdvance   payoutObservationDisposition = "advance"
	payoutObservationDuplicate payoutObservationDisposition = "duplicate"
	payoutObservationStale     payoutObservationDisposition = "stale"
	payoutObservationUnordered payoutObservationDisposition = "unordered"
	payoutObservationConflict  payoutObservationDisposition = "conflict"
)

// assessPayoutObservation is evaluated under the settlement installment lock.
// Acceptance identifies a single allocation and payout. The FC contract does
// not establish the semantics of a different attempt ID, so retain such an
// observation as conflicting evidence rather than treating it as a new payout.
func assessPayoutObservation(
	accepted extmerchantsettlement.SettlementAcceptance,
	previous *extmerchantsettlement.PayoutStatusObservation,
	observed extmerchantsettlement.PayoutStatusObservation,
) payoutObservationDisposition {
	accepted, valid := accepted.Normalize()
	if !valid || !observed.IsValid() || observed.PayoutID.String() != accepted.PayoutID ||
		observed.AllocationID.String() != accepted.AllocationID ||
		(observed.AttemptID != nil && observed.AttemptID.String() != accepted.PayoutAttemptID) {
		return payoutObservationConflict
	}

	if previous == nil {
		if observed.ChangedAt == nil {
			return payoutObservationUnordered
		}

		return payoutObservationAdvance
	}

	if previous.PayoutID != observed.PayoutID || previous.AllocationID != observed.AllocationID || !previous.IsValid() {
		return payoutObservationConflict
	}

	if observed.ChangedAt == nil || previous.ChangedAt == nil {
		if observed.Status == previous.Status && equalPayoutTimestamp(observed.ChangedAt, previous.ChangedAt) {
			return payoutObservationDuplicate
		}

		return payoutObservationUnordered
	}

	if observed.ChangedAt.Before(*previous.ChangedAt) {
		return payoutObservationStale
	}

	if observed.ChangedAt.Equal(*previous.ChangedAt) {
		if observed.Status == previous.Status {
			return payoutObservationDuplicate
		}

		return payoutObservationConflict
	}

	if !allowsPayoutObservation(previous.Status, observed.Status) {
		return payoutObservationConflict
	}

	return payoutObservationAdvance
}

func equalPayoutTimestamp(left, right *time.Time) bool {
	return (left == nil && right == nil) || (left != nil && right != nil && left.Equal(*right))
}

// Only a confirmed reversal can supersede successful payout evidence. A failed
// or cancelled allocation does not reopen entitlement capacity. Reads may
// skip intermediate states; UNKNOWN is uncertainty, not a financial failure.
func allowsPayoutObservation(previous, next extmerchantsettlement.PayoutStatus) bool {
	if previous == next {
		return true
	}

	switch previous {
	case extmerchantsettlement.PayoutRequested, extmerchantsettlement.PayoutUnknown:
		return next.IsValid()
	case extmerchantsettlement.PayoutProcessing:
		// The FC read contract is a snapshot, not an event stream. A first
		// observed reversal can follow an unobserved success.
		return next.IsValid() && next != extmerchantsettlement.PayoutRequested
	case extmerchantsettlement.PayoutSucceeded:
		return next == extmerchantsettlement.PayoutReversed
	default:
		return false
	}
}
