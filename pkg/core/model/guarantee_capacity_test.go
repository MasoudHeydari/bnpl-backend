package model_test

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func guaranteeAccount(
	status model.CreditAccountStatus,
	limit uint64,
	exposure uint64,
	currency model.Currency,
) model.CreditAccount {
	return model.CreditAccount{
		ID:                  model.CreditAccountID(uuid.New()),
		Currency:            currency,
		Status:              status,
		LimitAmountMinor:    limit,
		ExposureAmountMinor: exposure,
	}
}

func TestComputeGuaranteeCapacity(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)

	expiredByTime := guaranteeAccount(model.ActiveCreditAccountStatus, 700, 100, model.IRRCurrency)
	expiredByTime.ExpiresAt = &past

	activeWithFutureExpiry := guaranteeAccount(model.ActiveCreditAccountStatus, 300, 50, model.IRRCurrency)
	activeWithFutureExpiry.ExpiresAt = &future

	tests := []struct {
		name      string
		guarantee uint64
		accounts  []model.CreditAccount
		used      uint64
		remaining uint64
		over      bool
	}{
		{
			name:      "no accounts leaves the whole guarantee",
			guarantee: 1_000,
			used:      0,
			remaining: 1_000,
		},
		{
			name:      "usable account reserves limit not limit plus exposure",
			guarantee: 1_000,
			accounts: []model.CreditAccount{
				guaranteeAccount(model.ActiveCreditAccountStatus, 400, 150, model.IRRCurrency),
			},
			used:      400,
			remaining: 600,
		},
		{
			name:      "revoked account reserves exposure only",
			guarantee: 1_000,
			accounts: []model.CreditAccount{
				guaranteeAccount(model.RevokedCreditAccountStatus, 500, 120, model.IRRCurrency),
			},
			used:      120,
			remaining: 880,
		},
		{
			name:      "expired status account reserves exposure only",
			guarantee: 1_000,
			accounts: []model.CreditAccount{
				guaranteeAccount(model.ExpiredCreditAccountStatus, 500, 80, model.IRRCurrency),
			},
			used:      80,
			remaining: 920,
		},
		{
			name:      "active account past expiry reserves exposure only",
			guarantee: 1_000,
			accounts:  []model.CreditAccount{expiredByTime},
			used:      100,
			remaining: 900,
		},
		{
			name:      "active account before expiry reserves limit",
			guarantee: 1_000,
			accounts:  []model.CreditAccount{activeWithFutureExpiry},
			used:      300,
			remaining: 700,
		},
		{
			name:      "mixed accounts sum without double counting",
			guarantee: 1_000,
			accounts: []model.CreditAccount{
				guaranteeAccount(model.ActiveCreditAccountStatus, 400, 400, model.IRRCurrency),
				guaranteeAccount(model.ActiveCreditAccountStatus, 200, 0, model.IRRCurrency),
				guaranteeAccount(model.RevokedCreditAccountStatus, 900, 50, model.IRRCurrency),
			},
			used:      650,
			remaining: 350,
		},
		{
			name:      "usable account with exposure above limit reserves the exposure",
			guarantee: 1_000,
			accounts: []model.CreditAccount{
				guaranteeAccount(model.ActiveCreditAccountStatus, 100, 250, model.IRRCurrency),
			},
			used:      250,
			remaining: 750,
		},
		{
			name:      "exact fit leaves nothing remaining",
			guarantee: 500,
			accounts: []model.CreditAccount{
				guaranteeAccount(model.ActiveCreditAccountStatus, 500, 0, model.IRRCurrency),
			},
			used:      500,
			remaining: 0,
		},
		{
			name:      "over-committed guarantee floors remaining at zero",
			guarantee: 500,
			accounts: []model.CreditAccount{
				guaranteeAccount(model.ActiveCreditAccountStatus, 400, 0, model.IRRCurrency),
				guaranteeAccount(model.RevokedCreditAccountStatus, 400, 300, model.IRRCurrency),
			},
			used:      700,
			remaining: 0,
			over:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := model.ComputeGuaranteeCapacity(tt.guarantee, model.IRRCurrency, tt.accounts, now)

			require.NoError(t, err)
			require.Equal(t, model.IRRCurrency, got.Currency)
			require.Equal(t, tt.guarantee, got.GuaranteedLimit)
			require.Equal(t, tt.used, got.Used)
			require.Equal(t, tt.remaining, got.Remaining)
			require.Equal(t, tt.over, got.IsOverCommitted())
		})
	}
}

func TestComputeGuaranteeCapacityRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	t.Run("unknown currency", func(t *testing.T) {
		t.Parallel()

		_, err := model.ComputeGuaranteeCapacity(100, model.Currency("XXX"), nil, now)

		require.ErrorIs(t, err, model.ErrInvalidGuaranteeCapacity)
	})

	t.Run("guarantee out of signed range", func(t *testing.T) {
		t.Parallel()

		_, err := model.ComputeGuaranteeCapacity(model.MaxAmountMinor+1, model.IRRCurrency, nil, now)

		require.ErrorIs(t, err, model.ErrInvalidGuaranteeCapacity)
		require.ErrorIs(t, err, model.ErrAmountMinorOutOfRange)
	})

	t.Run("mixed currency account", func(t *testing.T) {
		t.Parallel()

		accounts := []model.CreditAccount{
			guaranteeAccount(model.ActiveCreditAccountStatus, 10, 0, model.USDCurrency),
		}

		_, err := model.ComputeGuaranteeCapacity(100, model.IRRCurrency, accounts, now)

		require.ErrorIs(t, err, model.ErrInvalidGuaranteeCapacity)
	})

	t.Run("sum overflow", func(t *testing.T) {
		t.Parallel()

		accounts := []model.CreditAccount{
			guaranteeAccount(model.ActiveCreditAccountStatus, math.MaxUint64, 0, model.IRRCurrency),
			guaranteeAccount(model.ActiveCreditAccountStatus, 1, 0, model.IRRCurrency),
		}

		_, err := model.ComputeGuaranteeCapacity(100, model.IRRCurrency, accounts, now)

		require.ErrorIs(t, err, model.ErrAmountMinorOverflow)
	})
}

func TestGuaranteeCapacityCanCommit(t *testing.T) {
	t.Parallel()

	capacity := model.GuaranteeCapacity{GuaranteedLimit: 100, Used: 60, Remaining: 40}

	require.True(t, capacity.CanCommit(0))
	require.True(t, capacity.CanCommit(40))
	require.False(t, capacity.CanCommit(41))
}

func TestAgreementGuaranteeCapacity(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	accounts := []model.CreditAccount{
		guaranteeAccount(model.ActiveCreditAccountStatus, 300, 100, model.IRRCurrency),
	}

	t.Run("guarantee agreement", func(t *testing.T) {
		t.Parallel()

		agreement := model.Agreement{
			AgreementType:           model.OrganizationalCreditGuaranteeAgreementType,
			GuaranteedLimitMinor:    1_000,
			GuaranteedLimitCurrency: model.IRRCurrency,
		}

		got, err := agreement.GuaranteeCapacity(accounts, now)

		require.NoError(t, err)
		require.Equal(t, uint64(300), got.Used)
		require.Equal(t, uint64(700), got.Remaining)
	})

	t.Run("cooperation agreement has no guarantee", func(t *testing.T) {
		t.Parallel()

		agreement := model.Agreement{
			AgreementType:           model.MerchantCooperationAgreementType,
			GuaranteedLimitCurrency: model.IRRCurrency,
		}

		_, err := agreement.GuaranteeCapacity(accounts, now)

		require.ErrorIs(t, err, model.ErrInvalidGuaranteeCapacity)
	})
}
