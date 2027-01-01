package grpc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	commonpb "github.com/parstis/bnpl-backend/gen/proto/financial/common/v1"
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
)

func TestCollectionBankReversalContractEvidence(t *testing.T) {
	root, collectionID := uuid.NewString(), uuid.NewString()
	attempt, historicalAttempt := uuid.NewString(), uuid.NewString()
	observedAt := time.Now().UTC()
	occurredAt := observedAt.Add(-time.Second)
	wire := &pb.CollectionPaymentStatusResponse{
		Snapshot: &pb.CollectionPaymentSnapshot{
			CollectionPaymentId: collectionID,
			Source:              &commonpb.BusinessSourceReference{Type: "bnpl_repayment_batch", Id: root},
			Revision:            1,
		},
		Status:           pb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_BANK_REVERSED,
		ProviderOutcome:  pb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_REVERSED,
		PostingOutcome:   pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_REVERSAL_PENDING,
		PaymentAttemptId: &attempt, AggregateRevision: 9,
		PostedAt: timestamppb.New(occurredAt.Add(-time.Minute)),
	}
	completeSnapshot(wire.Snapshot)
	wire.BankReversals = []*pb.CollectionBankReversal{{
		ReversalId: uuid.NewString(), PaymentAttemptId: historicalAttempt,
		ProviderEvidenceReference: "original-provider-evidence",
		Amount:                    &commonpb.Money{Currency: "IRR", AmountMinor: 1},
		ObservedAt:                timestamppb.New(observedAt), ProviderOccurredAt: timestamppb.New(occurredAt),
		PostingOutcome: pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_REVERSAL_PENDING,
	}}
	result, err := parseResult(wire)
	require.NoError(t, err)
	require.True(t, result.HasReversalEvidence())
	require.False(t, result.IsAuthoritativelySettled())
	require.Len(t, result.BankReversals, 1)
	reversal := result.BankReversals[0]
	require.Equal(t, wire.BankReversals[0].ReversalId, reversal.ReversalID)
	require.Equal(t, attempt, result.PaymentAttemptID)
	require.Equal(t, historicalAttempt, reversal.PaymentAttemptID)
	require.Equal(t, "original-provider-evidence", reversal.ProviderEvidenceReference)
	require.EqualValues(t, 1, reversal.AmountMinor)
	require.EqualValues(t, "IRR", reversal.Currency)
	require.True(t, reversal.ObservedAt.Equal(observedAt))
	require.NotNil(t, reversal.ProviderOccurredAt)
	require.True(t, reversal.ProviderOccurredAt.Equal(occurredAt))
	require.Equal(t, external.ReversalPending, reversal.PostingOutcome)
	require.Equal(t, external.ReversalPending, result.PostingOutcome)

	statusOnly := proto.Clone(wire).(*pb.CollectionPaymentStatusResponse)
	statusOnly.BankReversals = nil
	result, err = parseResult(statusOnly)
	require.NoError(t, err)
	require.True(t, result.HasReversalEvidence(), "authoritative aggregate signal survives absent details")
	require.Empty(t, result.BankReversals, "no synthetic reversal identity")

	contradiction := proto.Clone(wire).(*pb.CollectionPaymentStatusResponse)
	contradiction.Status = pb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_SUCCEEDED
	contradiction.ProviderOutcome = pb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_SUCCEEDED
	contradiction.PostingOutcome = pb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_POSTED
	result, err = parseResult(contradiction)
	require.NoError(t, err)
	require.True(t, result.HasReversalEvidence())
	require.False(t, result.IsAuthoritativelySettled(), "contradictory evidence cannot authorize a new local posting")

	for _, tc := range []struct {
		name   string
		mutate func(*pb.CollectionBankReversal)
	}{
		{"empty identity", func(r *pb.CollectionBankReversal) { r.ReversalId = "" }},
		{"missing original attempt", func(r *pb.CollectionBankReversal) { r.PaymentAttemptId = "" }},
		{"missing reference", func(r *pb.CollectionBankReversal) { r.ProviderEvidenceReference = "" }},
		{"missing amount", func(r *pb.CollectionBankReversal) { r.Amount = nil }},
		{"negative amount", func(r *pb.CollectionBankReversal) { r.Amount.AmountMinor = -1 }},
		{"foreign currency", func(r *pb.CollectionBankReversal) { r.Amount.Currency = "USD" }},
		{"missing observed at", func(r *pb.CollectionBankReversal) { r.ObservedAt = nil }},
		{"invalid provider time", func(r *pb.CollectionBankReversal) {
			r.ProviderOccurredAt = &timestamppb.Timestamp{Nanos: 1_000_000_000}
		}},
		{"unknown reversal posting outcome", func(r *pb.CollectionBankReversal) { r.PostingOutcome = 99 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := proto.Clone(wire).(*pb.CollectionPaymentStatusResponse)
			tc.mutate(input.BankReversals[0])
			_, err := parseResult(input)
			require.Error(t, err)
		})
	}
}
