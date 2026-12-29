package bootstrap

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewUseCases_NoopConfig(t *testing.T) {
	t.Parallel()

	app := testAppWithInfrastructure(t, noopTestConfig())
	usecases, err := app.NewUseCases()
	require.NoError(t, err)

	require.NotNil(t, usecases.OutboxPublisher)
	require.NotNil(t, usecases.Health)
	require.NotNil(t, usecases.Decision)
	require.NotNil(t, usecases.InstallmentLifecycle)
	require.NotNil(t, usecases.InstallmentRepayment)
	require.NotNil(t, usecases.RepaymentBatch)
	require.NotNil(t, usecases.FinancialCorePaymentResult)
	require.NotNil(t, usecases.FinancialCorePaymentReconciliation)
	require.NotNil(t, usecases.PaymentAttemptReconciliation)
	require.NotNil(t, usecases.PaymentAttemptExpiration)
	require.NotNil(t, usecases.SagaExecutor)
	require.NotNil(t, usecases.Contract)
	require.NotNil(t, usecases.Merchant)
	require.NotNil(t, usecases.MerchantTerminal)
	require.NotNil(t, usecases.MerchantPaymentLink)
	require.NotNil(t, usecases.CustomerAccount)
	require.NotNil(t, usecases.CustomerCredit)
	require.NotNil(t, usecases.CheckoutSession)
	require.NotNil(t, usecases.Collections)
	require.NotNil(t, usecases.MerchantParticipation)
	require.NotNil(t, usecases.DevelopmentOnboardingDrafts)
	require.NotNil(t, usecases.DevelopmentPointAnnexPolicies)
	require.NotNil(t, usecases.MerchantSettlement)
	require.NotNil(t, usecases.PolicyManagement)
	require.NotNil(t, usecases.RepaymentReminder)
}

func TestNewUseCases_InitializesOutboxPublisher(t *testing.T) {
	t.Parallel()

	app := testAppWithInfrastructure(t, noopTestConfig())
	usecases, err := app.NewUseCases()
	require.NoError(t, err)
	require.NotNil(t, usecases.OutboxPublisher)
}

func TestNewUseCases_RejectsMissingCheckoutHistoryStore(t *testing.T) {
	t.Parallel()

	app := testAppWithInfrastructure(t, noopTestConfig())
	app.Repos.CheckoutDecisionAllocation = nil

	usecases, err := app.NewUseCases()
	require.ErrorContains(t, err, "checkout decision allocation repository is required")
	require.Nil(t, usecases.Contract)
	require.Nil(t, usecases.CheckoutSession)
}
