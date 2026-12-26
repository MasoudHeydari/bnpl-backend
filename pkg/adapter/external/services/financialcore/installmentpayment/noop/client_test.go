package noop

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/installmentpayment"
)

func TestDisabledClientDoesNotCreateSession(t *testing.T) {
	t.Parallel()

	result, err := New().CreateInstallmentPayment(context.Background(), installmentpayment.CreateInstallmentPaymentInput{})
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
	require.Equal(t, installmentpayment.CreateInstallmentPaymentResult{}, result)
}
