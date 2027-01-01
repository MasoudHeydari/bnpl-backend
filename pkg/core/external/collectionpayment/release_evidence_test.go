package collectionpayment

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestReleaseEvidencePreservesCoveredHistoricalHandles(t *testing.T) {
	t.Parallel()
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	base := Result{Status: Released, ProviderOutcome: ProviderNotStarted, PostingOutcome: NotPosted, ReservationReleasedAt: &now}
	require.NoError(t, base.ValidateReleaseEvidence())
	bound := base
	bound.PaymentIntentID, bound.PaymentAttemptID, bound.PaymentSessionID = uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, reason := range []string{"collection_never_dispatched", "collection_token_not_sent", "collection_token_rejected"} {
		bound.ReasonCode = reason
		require.NoError(t, bound.ValidateReleaseEvidence())
	}
	cases := []struct {
		name   string
		mutate func(*Result)
	}{
		{"missing-reason", func(r *Result) { r.ReasonCode = "" }},
		{"unknown-reason", func(r *Result) { r.ReasonCode = "unknown" }},
		{"partial-handles", func(r *Result) { r.PaymentSessionID = "" }},
		{"failed", func(r *Result) { r.Status = Failed }},
		{"expired", func(r *Result) { r.Status = Expired }},
		{"unknown-provider", func(r *Result) { r.ProviderOutcome = ProviderUnknown }},
		{"provider-succeeded", func(r *Result) { r.ProviderOutcome = ProviderSucceeded }},
		{"posting", func(r *Result) { r.PostingOutcome = PostingPending }},
		{"missing-release-time", func(r *Result) { r.ReservationReleasedAt = nil }},
		{"link", func(r *Result) { r.PaymentLink = "https://example.invalid/pay" }},
		{"provider-paid-time", func(r *Result) { r.ProviderPaidAt = &now }},
		{"posted-time", func(r *Result) { r.PostedAt = &now }},
		{"posted-allocation", func(r *Result) { r.PostedAllocations = []PostedAllocation{{AmountMinor: 1}} }},
		{"sep-lineage", func(r *Result) { r.SepRetryLineage = &SepRetryLineage{} }},
		{"receipt", func(r *Result) { r.ReceiptFirstAccounting = &ReceiptFirstAccounting{} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := bound
			tc.mutate(&result)
			require.Error(t, result.ValidateReleaseEvidence())
		})
	}
}
