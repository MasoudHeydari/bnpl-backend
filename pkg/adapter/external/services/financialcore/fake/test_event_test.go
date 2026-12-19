//go:build development && (e2e || integration)

package fake_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/paymentresult"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type testPublisher struct {
	messages []messaging.Message
}

func (p *testPublisher) Publish(_ context.Context, _ string, msg messaging.Message) error {
	p.messages = append(p.messages, msg)

	return nil
}

func (*testPublisher) Close() error {
	return nil
}

func TestPaymentResultPublicationUsesExistingPaymentContractAndStableIdentity(t *testing.T) {
	t.Parallel()

	const topic = "financial.core.payment.results.v1"
	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.New(financialcorefake.Config{}, clk)
	require.NoError(t, err)
	_, input := checkoutCommands(t, client, clk.Now())
	payment, err := client.CreateCheckoutPayment(ctx, input)
	require.NoError(t, err)
	publisher := &testPublisher{}

	err = client.PublishPaymentResult(ctx, publisher, topic, payment.PaymentIntentID)
	require.Error(t, err)
	require.Empty(t, publisher.messages)

	err = client.SetCheckoutOutcome(payment.PaymentIntentID, checkoutpayment.SucceededPaymentStatus)
	require.NoError(t, err)
	require.NoError(t, client.PublishPaymentResult(ctx, publisher, topic, payment.PaymentIntentID))
	require.NoError(t, client.PublishPaymentResult(ctx, publisher, topic, payment.PaymentIntentID))
	require.Len(t, publisher.messages, 2)
	require.Equal(t, publisher.messages[0], publisher.messages[1])
	require.Equal(t, topic, publisher.messages[0].Topic)

	event, err := paymentresult.DecodePaymentResult(publisher.messages[0].Value)
	require.NoError(t, err)
	status, err := paymentresult.MapPaymentResultStatus(event.Status)
	require.NoError(t, err)
	require.Equal(t, model.SucceededFinancialPaymentResultStatus, status)
	require.Equal(t, input.SourceID, event.SourceID)
	require.Equal(t, payment.PaymentIntentID, event.PaymentIntentID)
	require.Equal(t, payment.InvoiceID, event.InvoiceID)
	require.EqualValues(t, input.AmountMinor, event.PaidAmountMinor)
	require.Equal(t, clk.Now(), event.PaidAt)
}
