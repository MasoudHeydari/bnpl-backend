package merchantrefund

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type recordingIntake struct {
	events []model.AuthoritativeMerchantRefund
}

func (r *recordingIntake) AcceptAuthoritativeRefund(_ context.Context, event model.AuthoritativeMerchantRefund) error {
	r.events = append(r.events, event)
	return nil
}

func TestHandlerRequiresFinalFinancialCoreEvidence(t *testing.T) {
	t.Parallel()
	intake := &recordingIntake{}
	handler, err := New(intake)
	require.NoError(t, err)
	const payload = `{"event_id":"event-1","event_type":"merchant_refund_result","event_version":"1","source_service":"financial-core","correlation_id":"corr-1","occurred_at":"2026-03-20T20:30:00Z","data":{"status":"succeeded","source_type":"bnpl_contract","source_id":"de9cd9ae-83a7-4300-8d21-e750b09bc1a3","refund_id":"refund-1","financial_refund_ref":"fc-ref-1","external_merchant_id":"3da915e5-4ee3-472c-964e-9064b4cd001a","currency":"IRR","remaining_gross_amount_minor":0,"revision":1,"reason_code":"return"}}`
	for _, bad := range []string{
		strings.Replace(payload, "financial-core", "merchant-service", 1),
		strings.Replace(payload, "succeeded", "accepted", 1),
		strings.Replace(payload, `"remaining_gross_amount_minor":0,`, "", 1),
		strings.Replace(payload, `"event_version":"1"`, `"event_version":"2"`, 1),
	} {
		require.True(t, messaging.IsNonRetryable(handler.Handle(context.Background(), messaging.Message{Value: []byte(bad)})))
	}

	require.Empty(t, intake.events)
	require.NoError(t, handler.Handle(context.Background(), messaging.Message{Value: []byte(payload)}))
	require.Len(t, intake.events, 1)
	require.Zero(t, intake.events[0].RemainingGrossAmountMinor, "explicit full refund is distinguishable from omitted amount")
	require.Equal(t, int64(1), intake.events[0].Revision)
}
