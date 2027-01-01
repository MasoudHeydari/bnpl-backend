package merchantsettlementuc

import extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"

// recordPayoutOutcome counts an already-committed authoritative outcome.
// A duplicate, unchanged status, stale, unordered, or conflicting observation
// supplies no new outcome and therefore leaves these seven counters untouched.
func (r *ProcessResult) recordPayoutOutcome(status extmerchantsettlement.PayoutStatus) {
	switch status {
	case extmerchantsettlement.PayoutRequested:
		r.Requested++

	case extmerchantsettlement.PayoutProcessing:
		r.Processing++

	case extmerchantsettlement.PayoutUnknown:
		r.Unknown++

	case extmerchantsettlement.PayoutSucceeded:
		r.Succeeded++

	case extmerchantsettlement.PayoutFailed:
		r.Failed++

	case extmerchantsettlement.PayoutCancelled:
		r.Cancelled++

	case extmerchantsettlement.PayoutReversed:
		r.Reversed++
	}
}
