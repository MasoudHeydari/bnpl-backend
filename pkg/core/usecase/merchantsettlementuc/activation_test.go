package merchantsettlementuc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestActivation_AbanPurchaseSettlesNetOnAzarFifth(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-a"))

	quote := h.activate(uc)

	require.True(t, quote.Assessed())
	require.Equal(t, model.RateBPS(300), quote.CommissionRateBPS)
	require.True(t, quote.CommissionUsedDefault)
	require.Equal(t, uint64(3_000_000), quote.MerchantTransactionFeeAmountMinor())

	commission := h.commission()
	require.Equal(t, model.AssessedMerchantCommissionStatus, commission.Status)
	require.Equal(t, testGrossAmountMinor, commission.GrossPurchaseAmountMinor)
	require.Equal(t, uint64(3_000_000), commission.CommissionAmountMinor)
	require.Equal(t, model.POSPurchaseChannel, commission.PurchaseChannel)

	plan := h.plan()
	require.Equal(t, model.PendingMerchantSettlementPlanStatus, plan.Status)
	require.Equal(t, testGrossAmountMinor, plan.GrossPurchaseAmountMinor)
	require.Equal(t, uint64(97_000_000), plan.NetSettlementAmountMinor)
	require.Equal(t, h.contract.ActivatedAt.UTC(), plan.ActivationRecognizedAt)

	installments := h.installments()
	require.Len(t, installments, 1)
	require.Equal(t, uint64(97_000_000), installments[0].AmountMinor)
	require.Equal(t, model.PendingMerchantSettlementInstallmentStatus, installments[0].Status)
	require.Equal(t, InstallmentIdempotencyKey(plan.ID, 1), installments[0].IdempotencyKey)
	require.Equal(
		t,
		jalali.Date{Year: 1404, Month: 9, Day: 5},
		jalali.FromTime(installments[0].DueAt.In(tehran(t))),
	)

	// Replaying the binding transaction does not create a second schedule.
	require.NoError(t, uc.RecordActivationTx(ctx, fakeTx{}, quote, *h.contract.ActivatedAt))
	require.Len(t, h.installments(), 1)
}

func TestFreezeOrigination_FailsClosedWhenFinancialCoreFeeIsNotEnabled(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	settings := defaultSettings("worker-a")
	settings.FinancialCoreFeeEnabled = false
	uc := h.useCase(settings)

	err := uc.FreezeOriginationTx(context.Background(), fakeTx{}, h.contract)
	require.ErrorIs(t, err, ErrFinancialCoreFeeNotEnabled)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable))
	require.Empty(t, h.store.commissions)
	require.Empty(t, h.store.plans)
}

func TestQuoteActivation_FailsClosedAfterFinancialCoreFeeIsDisabled(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	settings := defaultSettings("worker-a")
	require.NoError(t, h.useCase(settings).FreezeOriginationTx(ctx, fakeTx{}, h.contract))
	pinned := h.store.quotes[h.contract.ID]

	settings.FinancialCoreFeeEnabled = false
	_, err := h.useCase(settings).QuoteActivation(ctx, h.contract)
	require.ErrorIs(t, err, ErrFinancialCoreFeeNotEnabled)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable))
	require.Equal(t, pinned, h.store.quotes[h.contract.ID])
	require.Empty(t, h.store.commissions)
	require.Empty(t, h.store.plans)
}

func TestQuoteActivation_ZeroCommissionPassesClosedGate(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	allocation := h.store.allocations[h.contract.DecisionID]
	allocation.PurchaseChannel = model.OnlinePurchaseChannel
	h.contract.PurchaseChannel = model.OnlinePurchaseChannel
	h.store.allocations[h.contract.DecisionID] = allocation

	settings := defaultSettings("worker-a")
	settings.FinancialCoreFeeEnabled = false
	uc := h.useCase(settings)

	quote := h.activate(uc)
	require.True(t, quote.Assessed())
	require.Zero(t, quote.MerchantTransactionFeeAmountMinor())
	require.Equal(t, testGrossAmountMinor, h.plan().NetSettlementAmountMinor)
	pinned := h.store.quotes[h.contract.ID]
	require.Zero(t, pinned.CommissionAmountMinor)
	require.NotEmpty(t, pinned.SelectionEvidence)

	replayed, err := uc.QuoteActivation(context.Background(), h.contract)
	require.NoError(t, err)
	require.True(t, replayed.Assessed())
	require.Zero(t, replayed.MerchantTransactionFeeAmountMinor())
}

func TestRecordActivationRejectsUnassessedTerms(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	settings := defaultSettings("worker-a")
	uc := h.useCase(settings)

	err := uc.RecordActivationTx(context.Background(), fakeTx{}, ActivationQuote{}, *h.contract.ActivatedAt)
	require.True(t, cerr.IsCode(err, cerr.CodeInternalError))
	require.Zero(t, h.policies.calls)
	require.Empty(t, h.store.commissions)
	require.Empty(t, h.store.plans)
}

func TestQuoteActivation_PassesFinancingPlanCodeToBothPolicies(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-a"))

	require.NoError(t, uc.FreezeOriginationTx(context.Background(), fakeTx{}, h.contract))
	quote, err := uc.QuoteActivation(context.Background(), h.contract)
	require.NoError(t, err)

	planCode := h.contract.FinancingPlanCode
	require.Equal(t, planCode, quote.FinancingPlanCode)
	require.Equal(t, planCode, h.policies.commissionQuery.FinancingPlanCode)
	require.Equal(t, model.POSPurchaseChannel, h.policies.commissionQuery.PurchaseChannel)
	require.Equal(t, h.contract.MerchantProfileID, h.policies.commissionQuery.MerchantProfileID)
	require.Equal(t, planCode, h.policies.settlementQuery.FinancingPlanCode)
	require.Equal(t, h.contract.MerchantProfileID, h.policies.settlementQuery.MerchantProfileID)
}

func TestQuoteActivation_PolicyChangeBetweenEntitlementRetriesKeepsPinnedFee(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-a"))

	require.NoError(t, uc.FreezeOriginationTx(ctx, fakeTx{}, h.contract))
	// This publication is still within the existing signed rate limits.
	// Even the very first external attempt must charge the original rate.
	h.policies.publish(
		"within-agreement",
		`{"default_rate_bps":325,"channel_rates":{},"currency":"IRR"}`,
		settlementAzarFifth,
	)

	first, err := uc.QuoteActivation(ctx, h.contract)
	require.NoError(t, err)
	require.Equal(t, uint64(3_000_000), first.MerchantTransactionFeeAmountMinor())

	// A new version is published between the first entitlement attempt and
	// its retry: 5% commission and a two-month schedule.
	h.policies.publish(
		"v2",
		`{"default_rate_bps":500,"channel_rates":{},"currency":"IRR"}`,
		settlementTwoMonths,
	)

	retry, err := uc.QuoteActivation(ctx, h.contract)
	require.NoError(t, err)
	require.Equal(t, first.MerchantTransactionFeeAmountMinor(), retry.MerchantTransactionFeeAmountMinor())
	require.Equal(t, first.CommissionPolicy, retry.CommissionPolicy)
	require.Equal(t, first.SettlementPolicy, retry.SettlementPolicy)
	require.Equal(t, "v1", retry.SettlementPolicy.Version)

	require.NoError(t, uc.RecordActivationTx(ctx, fakeTx{}, retry, *h.contract.ActivatedAt))
	require.Equal(t, uint64(3_000_000), h.commission().CommissionAmountMinor)
	require.Equal(t, "v1", h.commission().PolicyVersion)
	require.Equal(t, "v1", h.plan().PolicyVersion)
	require.Len(t, h.installments(), 1, "the pinned single-installment schedule is applied, not the current one")
}

func TestQuoteActivation_WithdrawnCurrentPolicyDoesNotBreakPinnedActivation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-a"))

	require.NoError(t, uc.FreezeOriginationTx(ctx, fakeTx{}, h.contract))
	first, err := uc.QuoteActivation(ctx, h.contract)
	require.NoError(t, err)

	h.policies.withdrawn = true

	retry, err := uc.QuoteActivation(ctx, h.contract)
	require.NoError(t, err)
	require.Equal(t, first.MerchantTransactionFeeAmountMinor(), retry.MerchantTransactionFeeAmountMinor())
	require.Contains(t, h.policies.historicalLoaded, first.SettlementPolicy)
}

func TestQuoteActivation_MissingFrozenTermsFailsClosedWithoutResolvingPolicies(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-a"))

	_, err := uc.QuoteActivation(context.Background(), h.contract)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable))
	require.Empty(t, h.store.quotes)
	require.Zero(t, h.policies.calls)
}

func TestQuoteActivation_PinnedFeeRemainsNonzeroWithClosedGate(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)

	owner := h.useCase(defaultSettings("worker-a"))
	require.NoError(t, owner.FreezeOriginationTx(ctx, fakeTx{}, h.contract))
	_, err := owner.QuoteActivation(ctx, h.contract)
	require.NoError(t, err)

	disabled := defaultSettings("worker-a")
	disabled.FinancialCoreFeeEnabled = false

	// The pinned non-zero fee is neither zeroed nor sent while the gate is closed.
	_, err = h.useCase(disabled).QuoteActivation(ctx, h.contract)
	require.ErrorIs(t, err, ErrFinancialCoreFeeNotEnabled)
	require.Len(t, h.store.quotes, 1)
}
