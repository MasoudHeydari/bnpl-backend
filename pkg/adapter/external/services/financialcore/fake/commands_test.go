//go:build development

package fake_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/installmentpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestInstallmentPaymentDoesNotAttachAnotherPayerAndReplaysSession(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.New(financialcorefake.Config{InstallmentTTL: time.Minute}, clk)
	require.NoError(t, err)
	cmd := installmentpayment.CreateInstallmentPaymentInput{
		IdempotencyKey: "repayment",
		TenantID:       "tenant",
		ContextID:      "context",
		ContractID:     model.ContractID(uuid.New()),
		InstallmentID:  model.InstallmentID(uuid.New()),
		CustomerID:     model.CustomerID(uuid.New()),
		AmountMinor:    500,
		Currency:       "IRR",
		Channel:        model.GatewayPaymentChannel,
	}
	payer := model.BusinessPartnerPayerRef(model.BusinessPartnerID(uuid.New()))
	cmd.Payer = &payer

	_, err = client.CreateInstallmentPayment(ctx, cmd)
	require.ErrorIs(t, err, installmentpayment.ErrBusinessPartnerPayerNotSupported)
	cmd.Payer = nil

	created, err := client.CreateInstallmentPayment(ctx, cmd)
	require.NoError(t, err)
	require.NotEmpty(t, created.FinancialPaymentIntentID)
	require.Equal(t, clk.Now().Add(time.Minute), *created.ExpiresAt)
	expectedPaymentURL := *created.PaymentURL
	*created.PaymentURL = "changed"
	cmd.IdempotencyRecordID = "new-local-record"
	cmd.RequestFingerprint = "caller-metadata"

	replayed, err := client.CreateInstallmentPayment(ctx, cmd)
	require.NoError(t, err)
	require.Equal(t, created.FinancialPaymentIntentID, replayed.FinancialPaymentIntentID)
	require.Equal(t, created.FinancialPaymentSessionID, replayed.FinancialPaymentSessionID)
	require.Equal(t, expectedPaymentURL, *replayed.PaymentURL)
	require.True(t, replayed.ReusedIdempotentResult)

	cmd.AmountMinor++
	_, err = client.CreateInstallmentPayment(ctx, cmd)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
}
