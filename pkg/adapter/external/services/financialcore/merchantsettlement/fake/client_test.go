//go:build development

package fake_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/merchantsettlement/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
)

type testEntitlementValidator struct{}

func (testEntitlementValidator) ValidateSettlementEntitlement(merchantID, entitlementID, currency string, amount int64) error {
	if merchantID != "merchant-id" || entitlementID != "entitlement-id" || currency != "IRR" || amount > 500 {
		return errors.New("unknown settlement authority")
	}

	return nil
}

func TestConfiguredSettlementConcurrentReplayAndRecovery(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	client, err := fake.NewConfigured(clock.NewFixed(now, time.UTC), "succeeded", testEntitlementValidator{})
	require.NoError(t, err)
	version := int64(1)
	command := merchantsettlement.ExecuteInput{
		IdempotencyKey:        "settlement",
		SourceType:            "bnpl_installment",
		SourceID:              "source-id",
		SourceVersion:         &version,
		ExternalMerchantID:    "merchant-id",
		Currency:              "IRR",
		NetAmountMinor:        300,
		MerchantEntitlementID: "entitlement-id",
		DueAt:                 now,
	}
	first, err := client.Execute(ctx, command)
	require.NoError(t, err)
	require.True(t, first.Accepted)
	require.False(t, first.ReusedIdempotentResult)

	type result struct {
		outcome merchantsettlement.ExecuteResult
		err     error
	}

	const replays = 16
	results := make(chan result, replays)
	var group sync.WaitGroup
	for range replays {
		group.Go(func() {
			resultValue, err := client.Execute(ctx, command)
			results <- result{resultValue, err}
		})
	}

	group.Wait()
	close(results)
	for actual := range results {
		require.NoError(t, actual.err)
		require.Equal(t, first.InstructionID, actual.outcome.InstructionID)
		require.Equal(t, first.AttemptID, actual.outcome.AttemptID)
		require.True(t, actual.outcome.ReusedIdempotentResult)
	}

	version++
	_, err = client.Execute(ctx, command)
	require.ErrorIs(t, err, merchantsettlement.ErrPayloadConflict)

	conflict := command
	conflict.IdempotencyKey = "different-key-same-source"
	_, err = client.Execute(ctx, conflict)
	require.ErrorIs(t, err, merchantsettlement.ErrPayloadConflict)

	overflow := command
	overflow.IdempotencyKey = "new-instruction"
	overflow.SourceID = "another-installment"
	overflow.NetAmountMinor = 201
	_, err = client.Execute(ctx, overflow)
	require.ErrorContains(t, err, "unknown settlement authority")

	overflow.NetAmountMinor = 200
	_, err = client.Execute(ctx, overflow)
	require.NoError(t, err)

	snapshot, err := client.GetStatus(ctx, merchantsettlement.GetStatusInput{InstructionID: first.InstructionID})
	require.NoError(t, err)
	require.Equal(t, merchantsettlement.StatusSucceeded, snapshot.Status)
	require.Equal(t, now, *snapshot.SettledAt)

	*snapshot.SettledAt = time.Time{}
	*snapshot.OccurredAt = time.Time{}

	original, err := client.GetStatus(ctx, merchantsettlement.GetStatusInput{IdempotencyKey: command.IdempotencyKey})
	require.NoError(t, err)
	require.Equal(t, now, *original.SettledAt)
	require.Equal(t, now, *original.OccurredAt)

	adjust := merchantsettlement.AdjustInput{
		IdempotencyKey:         command.IdempotencyKey,
		SourceType:             command.SourceType,
		SourceID:               "adjustment-id",
		ExternalMerchantID:     command.ExternalMerchantID,
		MerchantEntitlementID:  command.MerchantEntitlementID,
		Currency:               command.Currency,
		RecoverableAmountMinor: 100,
		ReasonCode:             "refund",
	}
	adjusted, err := client.Adjust(ctx, adjust)
	require.NoError(t, err)
	require.NotEqual(t, first.InstructionID, adjusted.AdjustmentID)

	recovery, err := client.GetRecoveryStatus(ctx, merchantsettlement.GetRecoveryStatusInput{AdjustmentID: adjusted.AdjustmentID})
	require.NoError(t, err)
	require.Equal(t, merchantsettlement.StatusSucceeded, recovery.Status)
	require.NotEmpty(t, recovery.ResultRef)
	require.Equal(t, adjust.RecoverableAmountMinor, recovery.RecoverableAmountMinor)

	adjust.RecoverableAmountMinor++
	_, err = client.Adjust(ctx, adjust)
	require.ErrorIs(t, err, merchantsettlement.ErrPayloadConflict)
}

func TestConfiguredSettlementDefaultsToPending(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	client, err := fake.NewConfigured(clock.NewFixed(now, time.UTC), "", testEntitlementValidator{})
	require.NoError(t, err)
	cmd, err := client.Execute(ctx, merchantsettlement.ExecuteInput{
		IdempotencyKey:        "settlement",
		SourceType:            "bnpl_installment",
		SourceID:              "source-id",
		ExternalMerchantID:    "merchant-id",
		Currency:              "IRR",
		NetAmountMinor:        300,
		MerchantEntitlementID: "entitlement-id",
		DueAt:                 now,
	})
	require.NoError(t, err)
	result, err := client.GetStatus(ctx, merchantsettlement.GetStatusInput{InstructionID: cmd.InstructionID})
	require.NoError(t, err)
	require.Equal(t, merchantsettlement.StatusAccepted, result.Status)
	require.Nil(t, result.SettledAt)
	require.False(t, result.DefinitivelyNotSettled)

	missing, err := client.GetStatus(ctx, merchantsettlement.GetStatusInput{
		InstructionID:  cmd.InstructionID,
		IdempotencyKey: "another-key",
	})
	require.NoError(t, err)
	require.Equal(t, merchantsettlement.StatusUnknown, missing.Status)
	require.Equal(t, merchantsettlement.DispatchRetryUnconfirmed, missing.DispatchRetryAuthority)
}
