package model_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestAllocateNetByShareBPS_RemainderOnLast(t *testing.T) {
	t.Parallel()

	// 100 minor / 3 equal shares: floor gives 33,33 and last gets 34.
	amounts, err := model.AllocateNetByShareBPS(100, []model.RateBPS{3333, 3333, 3334})
	require.NoError(t, err)
	require.Equal(t, []uint64{33, 33, 34}, amounts)

	var sum uint64
	for _, a := range amounts {
		sum += a
	}
	require.Equal(t, uint64(100), sum)
}

// Half-up per share would give 1 for each 0.5001 share and overshoot a net of
// 3 after the third share; floor keeps the running total at or below net.
func TestAllocateNetByShareBPS_SmallNetManySharesNeverUnderflows(t *testing.T) {
	t.Parallel()

	shares := []model.RateBPS{1667, 1667, 1667, 1667, 1666, 1666}

	for net := uint64(0); net <= 20; net++ {
		amounts, err := model.AllocateNetByShareBPS(net, shares)
		require.NoError(t, err, "net=%d", net)

		var sum uint64
		for _, a := range amounts {
			sum += a
		}
		require.Equal(t, net, sum, "net=%d", net)
	}

	again, err := model.AllocateNetByShareBPS(3, shares)
	require.NoError(t, err)
	require.Equal(t, []uint64{0, 0, 0, 0, 0, 3}, again, "allocation must be deterministic")
}

func TestAllocateNetByShareBPS_RejectsZeroShare(t *testing.T) {
	t.Parallel()

	_, err := model.AllocateNetByShareBPS(100, []model.RateBPS{0, 10000})
	require.ErrorIs(t, err, model.ErrInvalidMerchantSettlementPlan)
}

func TestAllocateNetByShareBPS_RejectsBadShares(t *testing.T) {
	t.Parallel()

	_, err := model.AllocateNetByShareBPS(100, []model.RateBPS{5000, 4000})
	require.ErrorIs(t, err, model.ErrInvalidMerchantSettlementPlan)

	_, err = model.AllocateNetByShareBPS(100, nil)
	require.ErrorIs(t, err, model.ErrInvalidMerchantSettlementPlan)
}

func TestValidateSettlementInstallmentAmounts(t *testing.T) {
	t.Parallel()

	planID := model.MerchantSettlementPlanID(uuid.New())
	now := time.Now().UTC()

	installments := []model.MerchantSettlementInstallment{
		{
			PlanID:         planID,
			Sequence:       1,
			ShareBPS:       5000,
			AmountMinor:    50,
			DueAt:          now,
			Status:         model.PendingMerchantSettlementInstallmentStatus,
			IdempotencyKey: "k1",
		},
		{
			PlanID:         planID,
			Sequence:       2,
			ShareBPS:       5000,
			AmountMinor:    50,
			DueAt:          now,
			Status:         model.PendingMerchantSettlementInstallmentStatus,
			IdempotencyKey: "k2",
		},
	}

	require.NoError(t, model.ValidateSettlementInstallmentAmounts(100, installments))

	installments[1].AmountMinor = 49
	require.ErrorIs(t, model.ValidateSettlementInstallmentAmounts(100, installments), model.ErrInvalidMerchantSettlementPlan)
}

func TestMerchantSettlementPlanNetCheck(t *testing.T) {
	t.Parallel()

	plan := model.MerchantSettlementPlan{
		ContractID:               model.ContractID(uuid.New()),
		MerchantCommissionID:     model.MerchantCommissionID(uuid.New()),
		MerchantProfileID:        model.MerchantProfileID(uuid.New()),
		GrossPurchaseAmountMinor: 100,
		CommissionAmountMinor:    10,
		NetSettlementAmountMinor: 90,
		Currency:                 model.IRRCurrency,
		PolicyID:                 "merchant_settlement",
		PolicyVersion:            "v1",
		Status:                   model.PendingMerchantSettlementPlanStatus,
		ActivationRecognizedAt:   time.Now().UTC(),
	}
	require.NoError(t, plan.Validate())

	plan.NetSettlementAmountMinor = 89
	require.ErrorIs(t, plan.Validate(), model.ErrInvalidMerchantSettlementPlan)
}

func TestMerchantCommissionStatusTransitions(t *testing.T) {
	t.Parallel()

	require.True(t, model.AssessedMerchantCommissionStatus.CanTransitionTo(model.AdjustedMerchantCommissionStatus))
	require.True(t, model.CanceledMerchantCommissionStatus.IsTerminal())
	require.False(t, model.CanceledMerchantCommissionStatus.CanTransitionTo(model.AssessedMerchantCommissionStatus))
}
