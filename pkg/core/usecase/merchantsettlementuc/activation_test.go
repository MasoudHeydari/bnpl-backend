package merchantsettlementuc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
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

func TestQuoteActivation_FailsClosedWhenFinancialCoreFeeIsNotEnabled(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	settings := defaultSettings("worker-a")
	settings.FinancialCoreFeeEnabled = false
	uc := h.useCase(settings)

	_, err := uc.QuoteActivation(context.Background(), h.contract)
	require.ErrorIs(t, err, ErrFinancialCoreFeeNotEnabled)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable))
	require.Empty(t, h.store.commissions)
	require.Empty(t, h.store.plans)
}

func TestQuoteActivation_ZeroCommissionPassesClosedGate(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	allocation := h.store.allocations[h.contract.DecisionID]
	allocation.PurchaseChannel = model.OnlinePurchaseChannel
	h.store.allocations[h.contract.DecisionID] = allocation

	settings := defaultSettings("worker-a")
	settings.FinancialCoreFeeEnabled = false
	uc := h.useCase(settings)

	quote := h.activate(uc)
	require.True(t, quote.Assessed())
	require.Zero(t, quote.MerchantTransactionFeeAmountMinor())
	require.Equal(t, testGrossAmountMinor, h.plan().NetSettlementAmountMinor)
}

func TestQuoteActivation_DisabledAssessmentKeepsLegacyZeroFee(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	settings := defaultSettings("worker-a")
	settings.AssessmentEnabled = false
	settings.FinancialCoreFeeEnabled = false
	uc := h.useCase(settings)

	quote := h.activate(uc)
	require.False(t, quote.Assessed())
	require.Zero(t, quote.MerchantTransactionFeeAmountMinor())
	require.Zero(t, h.policies.calls)
	require.Empty(t, h.store.commissions)
	require.Empty(t, h.store.plans)
}

func TestQuoteActivation_PassesFinancingPlanCodeToBothPolicies(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("worker-a"))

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

	first, err := uc.QuoteActivation(ctx, h.contract)
	require.NoError(t, err)

	h.policies.withdrawn = true

	retry, err := uc.QuoteActivation(ctx, h.contract)
	require.NoError(t, err)
	require.Equal(t, first.MerchantTransactionFeeAmountMinor(), retry.MerchantTransactionFeeAmountMinor())
	require.Contains(t, h.policies.historicalLoaded, first.SettlementPolicy)
}

func TestQuoteActivation_MissingCurrentAndHistoricalPolicyFailsClosedWithoutPin(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	h.policies.withdrawn = true
	delete(h.policies.commissionHistory, h.policies.commissionRef)
	uc := h.useCase(defaultSettings("worker-a"))

	_, err := uc.QuoteActivation(context.Background(), h.contract)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable))
	require.Empty(t, h.store.quotes)
}

func TestQuoteActivation_PinnedFeeSurvivesAssessmentDisableButRespectsFeeGate(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)

	_, err := h.useCase(defaultSettings("worker-a")).QuoteActivation(ctx, h.contract)
	require.NoError(t, err)

	disabled := defaultSettings("worker-a")
	disabled.AssessmentEnabled = false
	disabled.FinancialCoreFeeEnabled = false

	// The pinned non-zero fee is neither zeroed nor sent while the gate is closed.
	_, err = h.useCase(disabled).QuoteActivation(ctx, h.contract)
	require.ErrorIs(t, err, ErrFinancialCoreFeeNotEnabled)
	require.Len(t, h.store.quotes, 1)
}

func TestNew_RejectsFinancialCoreFeeWithoutAssessment(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	settings := defaultSettings("worker-a")
	settings.AssessmentEnabled = false

	_, err := New(
		fakePool{s: h.store},
		commissionRepo{s: h.store},
		planRepo{s: h.store},
		installmentRepo{s: h.store},
		contractRepo{s: h.store},
		merchantRepo{s: h.store},
		allocationRepo{s: h.store},
		h.agreement,
		h.policies,
		h.policies,
		h.policies,
		h.client,
		h.clock,
		lognoop.New(),
		settings,
	)
	require.ErrorContains(t, err, "financial core fee requires commission assessment")
}
