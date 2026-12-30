package repaymentbatchuc

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
)

func TestCollectionSettlementUsesPrimaryReceiptNotSelectedAttempt(t *testing.T) {
	t.Parallel()
	postedAt := time.Now().UTC()
	actualIntent, actualAttempt := uuid.NewString(), uuid.NewString()
	selectedIntent, selectedAttempt := uuid.NewString(), uuid.NewString()
	receipt := &extcollection.ReceiptFirstAccounting{
		ReceiptID: uuid.NewString(), AppliedPaymentIntentID: actualIntent, AppliedPaymentAttemptID: actualAttempt,
		AccountedAt: postedAt, HistoricalIntentStatus: extcollection.HistoricalIntentCanceled,
		HistoricalAttemptStatus: extcollection.HistoricalAttemptCanceled,
	}
	result := extcollection.Result{
		CollectionPaymentID: uuid.NewString(), SourceID: uuid.New(), SnapshotRevision: 1, AggregateRevision: 2,
		Status: extcollection.Succeeded, PostingOutcome: extcollection.Posted, ProviderOutcome: extcollection.ProviderUnknown,
		PaymentIntentID: selectedIntent, PaymentAttemptID: selectedAttempt, PaymentLink: "https://example.test/sensitive",
		PostedAt: &postedAt, ReceiptFirstAccounting: receipt,
		SepRetryLineage: &extcollection.SepRetryLineage{},
		PostedAllocations: []extcollection.PostedAllocation{
			{AllocationID: uuid.New(), ItemID: uuid.New(), ComponentID: uuid.New(), AmountMinor: 100, PostingReference: "posting-1"},
			{AllocationID: uuid.New(), ItemID: uuid.New(), ComponentID: uuid.New(), AmountMinor: 200, PostingReference: "posting-2"},
		},
	}
	evidence, err := collectionSettlementEvidence(result)
	require.NoError(t, err)
	require.Equal(t, receipt.ReceiptID, *evidence.ReceiptID)
	require.True(t, json.Valid(evidence.Payload))
	require.Contains(t, string(evidence.Payload), actualIntent)
	require.Contains(t, string(evidence.Payload), actualAttempt)
	require.NotContains(t, string(evidence.Payload), selectedIntent)
	require.NotContains(t, string(evidence.Payload), selectedAttempt)
	require.NotContains(t, string(evidence.Payload), result.PaymentLink)
	result.PostedAllocations[0], result.PostedAllocations[1] = result.PostedAllocations[1], result.PostedAllocations[0]
	replay, err := collectionSettlementEvidence(result)
	require.NoError(t, err)
	require.Equal(t, evidence, replay)
	result.ReceiptFirstAccounting = nil
	_, err = collectionSettlementEvidence(result)
	require.Error(t, err)
	result.ReceiptFirstAccounting = receipt
	result.PostingOutcome = extcollection.PostingPending
	_, err = collectionSettlementEvidence(result)
	require.Error(t, err)
}
