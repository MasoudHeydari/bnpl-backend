package contractuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type pointExpiryTestContract struct {
	repo.ContractTxQueryer
	contractID model.ContractID
	eligible   bool
	err        error
}

func (q pointExpiryTestContract) CanExpireUnconfirmedPointContract(_ context.Context, id model.ContractID) (bool, error) {
	if id != q.contractID {
		return false, errors.New("wrong contract ID")
	}

	return q.eligible, q.err
}

func TestPointContractExpiryRequiresTransactionProof(t *testing.T) {
	t.Parallel()

	id := model.ContractID(uuid.New())
	ctx := context.Background()
	deps := newExpirePaymentPendingDeps(t, time.Now().UTC())
	safe, err := canExpireUnconfirmedPointContract(ctx, deps.contractTx, id)
	require.ErrorContains(t, err, "cannot prove point expiry safety")
	require.False(t, safe)

	source := pointExpiryTestContract{contractID: id, eligible: true}
	safe, err = canExpireUnconfirmedPointContract(ctx, source, id)
	require.NoError(t, err)
	require.True(t, safe)

	source.eligible = false
	safe, err = canExpireUnconfirmedPointContract(ctx, source, id)
	require.NoError(t, err)
	require.False(t, safe)

	source.err = errors.New("expiry verification unavailable")
	safe, err = canExpireUnconfirmedPointContract(ctx, source, id)
	require.ErrorIs(t, err, source.err)
	require.False(t, safe)
}

func TestExpireAbandonedPointContractBothModes(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name      string
		upfront   bool
		eligible  bool
		finalized int64
	}{
		{name: "without payment attempt", eligible: true},
		{name: "cancel local upfront attempt", upfront: true, eligible: true, finalized: 1},
		{name: "do not expire a protected claim", upfront: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			now := time.Now().UTC()
			deps := newExpirePaymentPendingDeps(t, now)
			uc := deps.newUseCase(t, time.Minute, 100)
			contract := samplePaymentPendingContract(now.Add(-time.Hour))
			pointSession := model.CheckoutSessionID(uuid.New())
			contract.PointCheckoutSessionID = &pointSession
			contract.FinancingInitialPayment = test.upfront
			q := pointExpiryTestContract{
				ContractTxQueryer: deps.contractTx,
				contractID:        contract.ID,
				eligible:          test.eligible,
			}

			if test.eligible {
				expiredContract := contract
				expiredContract.Status = model.ExpiredContractStatus
				deps.contractTx.EXPECT().MarkExpired(ctx, contract.ID, now).Return(expiredContract, nil).Once()
				if test.upfront {
					local := model.PaymentAttempt{
						ID: model.PaymentAttemptID(uuid.New()), State: model.CreatedPaymentAttemptState,
					}
					deps.paymentAttemptTx.EXPECT().GetByContractIDAndPurposeWithItems(
						ctx, contract.ID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
					).Return(local, nil).Once()
					deps.paymentAttemptTx.EXPECT().MarkCanceledFromCreated(
						ctx,
						local.ID,
						"contract_expired_before_payment_submission",
						now,
						now,
					).Return(local, nil).Once()
				} else {
					deps.paymentAttemptTx.EXPECT().GetByContractIDAndPurposeWithItems(
						ctx, contract.ID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
					).Return(model.PaymentAttempt{}, cerr.ResourceNotFound(nil)).Once()
				}

				deps.installmentTx.EXPECT().ExpireOfferedByContractID(ctx, contract.ID, now).Return(int64(2), nil).Once()
				deps.installmentChargeTx.EXPECT().CancelOfferedByContractID(ctx, contract.ID, now).Return(int64(1), nil).Once()
				deps.idGenerator.EXPECT().Generate().Return("point-expiry-audit").Once()
				deps.outboxTx.EXPECT().Create(ctx, testifymock.Anything).Return(model.OutboxMessage{}, nil).Once()
			}

			counts, expired, err := uc.expirePaymentPendingContract(
				ctx,
				deps.tx,
				q,
				deps.installmentTx,
				deps.installmentChargeTx,
				deps.paymentAttemptTx,
				deps.decisionTx,
				deps.outboxTx,
				contract,
				now,
			)
			require.NoError(t, err)
			require.Equal(t, test.eligible, expired)
			require.Equal(t, test.finalized, counts.finalizedPaymentAttempts)
			if test.eligible {
				require.EqualValues(t, 2, counts.expiredInstallments)
				require.EqualValues(t, 1, counts.canceledCharges)
			}
		})
	}
}
