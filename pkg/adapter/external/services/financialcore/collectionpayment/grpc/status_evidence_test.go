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
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCollectionV10StatusEvidenceKeepsAccountingAndHistoryIndependent(t *testing.T) {
	t.Parallel()
	oldIntent, oldAttempt := uuid.NewString(), uuid.NewString()
	newIntent, newAttempt, newSession := uuid.NewString(), uuid.NewString(), uuid.NewString()
	admission, receipt := uuid.NewString(), uuid.NewString()
	accountedAt := time.Now().UTC()
	wire := &collectionpb.CollectionPaymentStatusResponse{
		Snapshot:          &collectionpb.CollectionPaymentSnapshot{CollectionPaymentId: uuid.NewString(), Source: &commonpb.BusinessSourceReference{Type: "bnpl_repayment_batch", Id: uuid.NewString()}, Revision: 1},
		Status:            collectionpb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_ACCOUNTING_PENDING,
		ProviderOutcome:   collectionpb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_SUCCEEDED,
		PostingOutcome:    collectionpb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_PENDING,
		AggregateRevision: 19,
		PaymentIntentId:   &newIntent, PaymentAttemptId: &newAttempt, PaymentSessionId: &newSession,
	}
	completeSnapshot(wire.Snapshot)
	absent, err := parseResult(wire)
	require.NoError(t, err)
	require.Nil(t, absent.SepRetryLineage)
	require.Nil(t, absent.ReceiptFirstAccounting)
	require.Nil(t, absent.ReservationReleasedAt)
	wire.SepRetryLineage = &collectionpb.CollectionSepRetryLineage{
		AdmissionId: admission, PreviousPaymentIntentId: oldIntent, PreviousPaymentAttemptId: oldAttempt,
		RetryMode:                  collectionpb.CollectionSepRetryMode_COLLECTION_SEP_RETRY_MODE_UNRESOLVED_AFTER_WINDOW,
		ReplacementPaymentIntentId: &newIntent, ReplacementPaymentAttemptId: &newAttempt, ReplacementPaymentSessionId: &newSession,
		PredecessorCollected: true,
	}
	wire.ReceiptFirstAccounting = &collectionpb.CollectionReceiptFirstAccounting{
		ReceiptId: receipt, AppliedPaymentIntentId: oldIntent, AppliedPaymentAttemptId: oldAttempt, AccountedAt: timestamppb.New(accountedAt),
		HistoricalIntentStatus:  collectionpb.CollectionHistoricalIntentStatus_COLLECTION_HISTORICAL_INTENT_STATUS_PROCESSING,
		HistoricalAttemptStatus: collectionpb.CollectionHistoricalAttemptStatus_COLLECTION_HISTORICAL_ATTEMPT_STATUS_STARTED,
	}
	result, err := parseResult(wire)
	require.NoError(t, err)
	require.Equal(t, newIntent, result.PaymentIntentID)
	require.Equal(t, oldIntent, result.ReceiptFirstAccounting.AppliedPaymentIntentID)
	require.Equal(t, oldAttempt, result.ReceiptFirstAccounting.AppliedPaymentAttemptID)
	require.Equal(t, external.HistoricalIntentProcessing, result.ReceiptFirstAccounting.HistoricalIntentStatus)
	require.Equal(t, external.HistoricalAttemptStarted, result.ReceiptFirstAccounting.HistoricalAttemptStatus)
	require.Equal(t, receipt, result.ReceiptFirstAccounting.ReceiptID)
	require.True(t, accountedAt.Equal(result.ReceiptFirstAccounting.AccountedAt))
	require.Equal(t, model.SepRetryUnresolvedAfterWindow, result.SepRetryLineage.Mode)
	require.True(t, result.SepRetryLineage.PredecessorCollected)
	require.False(t, result.IsAuthoritativelySettled(), "provider or receipt evidence alone must not apply pending posting")

	for _, tc := range []struct {
		name   string
		mutate func(*collectionpb.CollectionPaymentStatusResponse)
	}{
		{"missing accounting time", func(v *collectionpb.CollectionPaymentStatusResponse) { v.ReceiptFirstAccounting.AccountedAt = nil }},
		{"bad receipt id", func(v *collectionpb.CollectionPaymentStatusResponse) {
			v.ReceiptFirstAccounting.ReceiptId = "not-a-receipt"
		}},
		{"unknown historical intent", func(v *collectionpb.CollectionPaymentStatusResponse) {
			v.ReceiptFirstAccounting.HistoricalIntentStatus = 999
		}},
		{"unknown mode", func(v *collectionpb.CollectionPaymentStatusResponse) { v.SepRetryLineage.RetryMode = 999 }},
		{"incomplete replacement", func(v *collectionpb.CollectionPaymentStatusResponse) {
			v.SepRetryLineage.ReplacementPaymentAttemptId = nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := proto.Clone(wire).(*collectionpb.CollectionPaymentStatusResponse)
			tc.mutate(changed)
			_, err := parseResult(changed)
			require.Error(t, err)
		})
	}
}

func TestCollectionReleasedRequiresDefinitiveUnstartedEvidence(t *testing.T) {
	t.Parallel()
	at := time.Now().UTC()
	wire := &collectionpb.CollectionPaymentStatusResponse{
		Snapshot:              &collectionpb.CollectionPaymentSnapshot{CollectionPaymentId: uuid.NewString(), Source: &commonpb.BusinessSourceReference{Type: "bnpl_repayment_batch", Id: uuid.NewString()}, Revision: 1},
		Status:                collectionpb.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_RELEASED,
		ProviderOutcome:       collectionpb.CollectionProviderOutcome_COLLECTION_PROVIDER_OUTCOME_NOT_STARTED,
		PostingOutcome:        collectionpb.CollectionPostingOutcome_COLLECTION_POSTING_OUTCOME_NOT_POSTED,
		ReservationReleasedAt: timestamppb.New(at), AggregateRevision: 2,
	}
	completeSnapshot(wire.Snapshot)
	result, err := parseResult(wire)
	require.NoError(t, err)
	require.Equal(t, external.Released, result.Status)
	require.True(t, at.Equal(*result.ReservationReleasedAt))
	require.False(t, result.IsAuthoritativelySettled())
	wire.ReservationReleasedAt = nil
	_, err = parseResult(wire)
	require.Error(t, err)
	wire.ReservationReleasedAt = timestamppb.New(at)
	intent := uuid.NewString()
	wire.PaymentIntentId = &intent
	_, err = parseResult(wire)
	require.Error(t, err)
	attempt, session := uuid.NewString(), uuid.NewString()
	wire.PaymentAttemptId = &attempt
	wire.PaymentSessionId = &session
	_, err = parseResult(wire)
	require.Error(t, err, "all handles without authoritative reason are insufficient")
	reason := "collection_token_not_sent"
	wire.ReasonCode = &reason
	result, err = parseResult(wire)
	require.NoError(t, err)
	require.Equal(t, intent, result.PaymentIntentID)
	require.Equal(t, attempt, result.PaymentAttemptID)
	require.Equal(t, session, result.PaymentSessionID)

}
