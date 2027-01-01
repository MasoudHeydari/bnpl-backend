package financialcorepaymentreconciliationuc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
)

func TestNewRejectsMissingPaymentReconciliationRepositoriesAndClock(t *testing.T) {
	cases := []struct {
		name string
		omit func(*UseCase)
	}{
		{"pool", func(u *UseCase) { u.pool = nil }},
		{"payment result use case", func(u *UseCase) { u.paymentResult = nil }},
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
		{"logger", func(u *UseCase) { u.logger = nil }},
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
				paymentResult: &financialcorepaymentresultuc.UseCase{}, idGenerator: mock.NewIdentifierGenerator(t),
				fingerprintHasher: sha256fingerprint.New(), logger: lognoop.New(), observer: mock.NewFinancialCorePaymentReconciliationObserver(t),
			}
			if tc.omit != nil {
				tc.omit(&d)
			}

			u, err := New(
				d.pool,
				d.paymentResult,
				d.inbox,
				d.outbox,
				d.paymentAttempt,
				d.contract,
				d.installment,
				d.installmentCharge,
				d.creditAccount,
				d.fingerprintHasher,
				d.idGenerator,
				"reconciliation.acknowledgements",
				"audit.events",
				time.Second,
				time.Minute,
				d.clock,
				d.logger,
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
