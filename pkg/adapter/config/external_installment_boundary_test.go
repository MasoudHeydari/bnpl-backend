package config

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/installmentpayment"
)

func TestInstallmentPaymentDoesNotSimulateUnderGRPCProvider(t *testing.T) {
	t.Parallel()

	cfg := Config{External: External{FinancialCore: ExternalFinancialCore{Provider: "grpc"}}}
	client, err := cfg.NewExternalInstallmentPaymentClient(nil, nil)
	require.NoError(t, err)
	result, err := client.CreateInstallmentPayment(context.Background(), installmentpayment.CreateInstallmentPaymentInput{})
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
	require.Equal(t, installmentpayment.CreateInstallmentPaymentResult{}, result)
}
