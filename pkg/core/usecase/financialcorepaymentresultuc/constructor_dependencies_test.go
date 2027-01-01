package financialcorepaymentresultuc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
)

func TestNewRejectsMissingPaymentResultRepositoriesAndClock(t *testing.T) {
	cases := []struct {
		name string
		omit func(*UseCase)
	}{
		{"pool", func(u *UseCase) { u.pool = nil }},
		{"contract use case", func(u *UseCase) { u.contractUC = nil }},
		{"checkout session use case", func(u *UseCase) { u.checkoutSessionUC = nil }},
		{"checkout payment client", func(u *UseCase) { u.checkoutPaymentClient = nil }},
		{"inbox repository", func(u *UseCase) { u.inbox = nil }},
		{"outbox repository", func(u *UseCase) { u.outbox = nil }},
		{"payment attempt repository", func(u *UseCase) { u.paymentAttempt = nil }},
		{"contract repository", func(u *UseCase) { u.contract = nil }},
		{"installment repository", func(u *UseCase) { u.installment = nil }},
		{"installment charge repository", func(u *UseCase) { u.installmentCharge = nil }},
		{"credit account repository", func(u *UseCase) { u.creditAccount = nil }},
		{"clock", func(u *UseCase) { u.clock = nil }},
		{"id generator", func(u *UseCase) { u.idGenerator = nil }},
		{"fingerprint generator", func(u *UseCase) { u.fingerprintHasher = nil }},
		{"business metrics", func(u *UseCase) { u.businessMetrics = nil }},
		{"observer", func(u *UseCase) { u.observer = nil }},
		{"complete configuration", nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := UseCase{
				pool: mock.NewPool(t), inbox: mock.NewInbox(t), outbox: mock.NewOutbox(t),
				paymentAttempt: mock.NewPaymentAttempt(t), contract: mock.NewContract(t),
				installment: mock.NewInstallment(t), installmentCharge: mock.NewInstallmentCharge(t),
				creditAccount: mock.NewCreditAccount(t), clock: mock.NewClock(t),
				contractUC: &contractuc.UseCase{}, checkoutSessionUC: noopCheckoutSessionPaymentHook{},
				checkoutPaymentClient: mock.NewCheckoutPaymentClient(t), idGenerator: testIDGenerator{},
				fingerprintHasher: testFingerprintHasher(), businessMetrics: metricsnoop.New(), observer: newTestObserver(t),
			}
			if tc.omit != nil {
				tc.omit(&d)
			}

			u, err := New(
				d.pool,
				d.contractUC,
				d.checkoutSessionUC,
				d.checkoutPaymentClient,
				d.inbox,
				d.outbox,
				d.paymentAttempt,
				d.contract,
				d.installment,
				d.installmentCharge,
				d.creditAccount,
				d.idGenerator,
				d.fingerprintHasher,
				testPaymentApplicationResultsDestination,
				testAuditDestination,
				d.clock,
				0,
				d.businessMetrics,
				d.observer,
			)
			if tc.omit == nil {
				require.NoError(t, err)
				require.NotNil(t, u)
				return
			}

			require.ErrorContains(t, err, tc.name)
			require.Nil(t, u)
		})
	}
}

func TestValidateCollectionsCoordination(t *testing.T) {
	u := &UseCase{}
	require.ErrorContains(t, u.ValidateCollectionsCoordination(), "customer profile repository")

	u.WithCollectionsCoordination(mock.NewCustomerProfile(t), nil)
	require.ErrorContains(t, u.ValidateCollectionsCoordination(), "collections reassessment")

	// Exercise startup validation only. The callback must not execute while
	// checking wiring, and no payment or Collections operation is simulated.
	u.WithCollectionsCoordination(mock.NewCustomerProfile(t), func(context.Context, model.CustomerID) error {
		t.Fatal("startup validation unexpectedly executed collections reassessment")
		return nil
	})
	require.NoError(t, u.ValidateCollectionsCoordination())
}
