package config

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	collectionpaymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	financingcancellationv1 "github.com/parstis/bnpl-backend/gen/proto/financial/financingcancellation/v1"
	paymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payment/v1"
)

func TestFinancialCoreCandidateWirePresence(t *testing.T) {
	t.Parallel()

	// The absent and explicitly false forms are both valid wire encodings;
	// they must not collapse into the same retry authority.
	absent := &paymentv1.GetPaymentStatusResponse{}
	denied := &paymentv1.GetPaymentStatusResponse{
		RetryAllowed: proto.Bool(false),
	}
	field := denied.ProtoReflect().Descriptor().Fields().ByNumber(9)
	require.Equal(t, protoreflect.Name("retry_allowed"), field.Name())
	require.True(t, field.HasPresence())
	require.False(t, absent.ProtoReflect().Has(field))
	require.True(t, denied.ProtoReflect().Has(field))

	wire, err := proto.Marshal(denied)
	require.NoError(t, err)

	replayed := &paymentv1.GetPaymentStatusResponse{}
	require.NoError(t, proto.Unmarshal(wire, replayed))
	require.True(t, replayed.ProtoReflect().Has(field))
	require.False(t, replayed.GetRetryAllowed())
	require.Nil(t, replayed.ReceiptFirstAccounting)

	require.Equal(t, protoreflect.Name("payment_attempt_id"), (&paymentv1.GetPaymentStatusRequest{}).ProtoReflect().Descriptor().Fields().ByNumber(3).Name())
	require.Equal(t, protoreflect.Name("receipt_first_accounting"), denied.ProtoReflect().Descriptor().Fields().ByNumber(14).Name())

	collection := &collectionpaymentv1.CollectionPaymentStatusResponse{}
	collectionFields := collection.ProtoReflect().Descriptor().Fields()
	require.Equal(t, protoreflect.Name("reservation_released_at"), collectionFields.ByNumber(16).Name())
	require.True(t, collectionFields.ByNumber(16).HasPresence())
	require.Equal(t, protoreflect.Name("sep_retry_lineage"), collectionFields.ByNumber(17).Name())
	require.Equal(t, protoreflect.Name("receipt_first_accounting"), collectionFields.ByNumber(18).Name())
	require.EqualValues(t, 10, collectionpaymentv1.CollectionPaymentStatus_COLLECTION_PAYMENT_STATUS_RELEASED)
	require.Nil(t, collection.ReceiptFirstAccounting)

	cancellation := &financingcancellationv1.FinancingCancellationReceipt{}
	fields := cancellation.ProtoReflect().Descriptor().Fields()
	require.Equal(t, protoreflect.Name("debt_adjustment"), fields.ByNumber(4).Name())
	require.Equal(t, protoreflect.Name("wallet_refund"), fields.ByNumber(5).Name())
	require.True(t, fields.ByNumber(5).HasPresence())
	require.Nil(t, cancellation.WalletRefund)
}
