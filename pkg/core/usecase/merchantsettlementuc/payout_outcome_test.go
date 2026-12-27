package merchantsettlementuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
)

func TestRecordPayoutOutcomeIsMutuallyExclusive(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status extmerchantsettlement.PayoutStatus
		want   ProcessResult
	}{
		{extmerchantsettlement.PayoutRequested, ProcessResult{Requested: 1}},
		{extmerchantsettlement.PayoutProcessing, ProcessResult{Processing: 1}},
		{extmerchantsettlement.PayoutUnknown, ProcessResult{Unknown: 1}},
		{extmerchantsettlement.PayoutSucceeded, ProcessResult{Succeeded: 1}},
		{extmerchantsettlement.PayoutFailed, ProcessResult{Failed: 1}},
		{extmerchantsettlement.PayoutCancelled, ProcessResult{Cancelled: 1}},
		{extmerchantsettlement.PayoutReversed, ProcessResult{Reversed: 1}},
		{"", ProcessResult{}},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			var got ProcessResult
			got.recordPayoutOutcome(tc.status)
			require.Equal(t, tc.want, got)
		})
	}
}
