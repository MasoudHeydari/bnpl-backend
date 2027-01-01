package grpc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	collectionpb "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	commonpb "github.com/parstis/bnpl-backend/gen/proto/financial/common/v1"
)

func completeSnapshot(s *collectionpb.CollectionPaymentSnapshot) {
	now := time.Now().UTC()
	version := int64(1)
	s.Source.Version = &version
	s.Description = "repayment"
	s.PayerCustomerId = uuid.NewString()
	s.ObligorCustomerId = s.PayerCustomerId
	s.PaymentAmount = &commonpb.Money{Currency: "IRR", AmountMinor: 1}
	s.Items = []*collectionpb.CollectionItem{{ItemId: uuid.NewString()}}
	s.AcceptedAt = timestamppb.New(now)
	s.ExpiresAt = timestamppb.New(now.Add(10 * time.Minute))
}

func TestCollectionStatusKeepsSnapshotAndTechnicalIdentitiesSeparate(t *testing.T) {
	t.Parallel()

	root, collectionID := uuid.New(), uuid.NewString()
	intent, attempt, session := uuid.NewString(), uuid.NewString(), uuid.NewString()
	wire := &collectionpb.CollectionPaymentStatusResponse{
		Snapshot: &collectionpb.CollectionPaymentSnapshot{
			CollectionPaymentId: collectionID,
			Source:              &commonpb.BusinessSourceReference{Type: "bnpl_repayment_batch", Id: root.String()},
			Revision:            1,
		},
		Status:          collectionpb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_REQUIRES_CUSTOMER_ACTION,
		ProviderOutcome: collectionpb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_PENDING,
		PostingOutcome:  collectionpb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_NOT_POSTED,
		PaymentIntentId: &intent, PaymentAttemptId: &attempt, PaymentSessionId: &session,
		AggregateRevision: 23,
	}
	completeSnapshot(wire.Snapshot)
	result, err := parseResult(wire)
	require.NoError(t, err)
	require.Equal(t, root, result.SourceID)
	require.Equal(t, collectionID, result.CollectionPaymentID)
	require.Equal(t, intent, result.PaymentIntentID)
	require.Equal(t, attempt, result.PaymentAttemptID)
	require.Equal(t, session, result.PaymentSessionID)
	require.EqualValues(t, 1, result.SnapshotRevision)
	require.EqualValues(t, 23, result.AggregateRevision)
	require.False(t, result.IsAuthoritativelySettled())
}

func TestCollectionStatusRejectsMissingRevisionAndInvalidTimestamps(t *testing.T) {
	t.Parallel()
	wire := &collectionpb.CollectionPaymentStatusResponse{
		Snapshot:          &collectionpb.CollectionPaymentSnapshot{CollectionPaymentId: uuid.NewString(), Source: &commonpb.BusinessSourceReference{Type: "bnpl_repayment_batch", Id: uuid.NewString()}, Revision: 1},
		Status:            collectionpb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_ACCOUNTING_PENDING,
		ProviderOutcome:   collectionpb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_SUCCEEDED,
		PostingOutcome:    collectionpb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_PENDING,
		AggregateRevision: 2,
	}
	completeSnapshot(wire.Snapshot)
	for _, tc := range []struct {
		name   string
		mutate func(*collectionpb.CollectionPaymentStatusResponse)
	}{
		{"missing revision", func(v *collectionpb.CollectionPaymentStatusResponse) { v.AggregateRevision = 0 }},
		{"negative revision", func(v *collectionpb.CollectionPaymentStatusResponse) { v.AggregateRevision = -1 }},
		{"invalid provider paid time", func(v *collectionpb.CollectionPaymentStatusResponse) {
			v.ProviderPaidAt = &timestamppb.Timestamp{Seconds: 1 << 60}
		}},
		{"invalid posted time", func(v *collectionpb.CollectionPaymentStatusResponse) {
			v.PostedAt = &timestamppb.Timestamp{Nanos: 1_000_000_000}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := proto.Clone(wire).(*collectionpb.CollectionPaymentStatusResponse)
			tc.mutate(input)
			_, err := parseResult(input)
			require.Error(t, err)
		})
	}
}
