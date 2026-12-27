package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

var (
	settlementFixtureTemplateID    = model.AgreementTemplateID(agreementfixture.MerchantCooperationTemplateID)
	settlementFixturePlanID        = model.FinancingPlanID(financingplanfixture.PayIn4UpfrontPlanID)
	settlementFixturePlanVersionID = model.FinancingPlanVersionID(financingplanfixture.PayIn4UpfrontVersionID)
)

type signedFixtureRepo struct {
	value model.Agreement
}

type signedFixtureQuery struct {
	repo.AgreementTxQueryer
	value model.Agreement
}

func (s *signedFixtureRepo) Tx(repo.Tx) repo.AgreementTxQueryer {
	return signedFixtureQuery{value: s.value}
}

func (s signedFixtureQuery) GetByID(_ context.Context, id model.AgreementID) (model.Agreement, error) {
	if s.value.ID != id || id.IsZero() {
		return model.Agreement{}, notFound()
	}

	return s.value, nil
}

func fixtureSignedTerms(t *testing.T, policies *fakePolicies, at time.Time) json.RawMessage {
	t.Helper()

	issuedSchedule, err := policies.settlement.Evaluate(at)
	require.NoError(t, err)

	channelBounds := []struct {
		channel model.PurchaseChannel
		min     model.RateBPS
		max     model.RateBPS
	}{
		{channel: model.POSPurchaseChannel, min: 250, max: 350},
		{channel: model.OnlinePurchaseChannel, min: 0, max: 0},
		{channel: model.PaymentLinkPurchaseChannel, min: 0, max: 0},
	}

	terms := model.MerchantAgreementTerms{
		Schema:   model.AgreementSnapshotVersion,
		Currency: model.IRRCurrency,
	}

	for _, bounds := range channelBounds {
		rate, err := policies.commission.Evaluate(bounds.channel)
		require.NoError(t, err)

		terms.Rows = append(terms.Rows, model.MerchantAgreementCommercialRow{
			PlanID:                 settlementFixturePlanID,
			PlanVersionID:          settlementFixturePlanVersionID,
			PlanVersion:            1,
			PlanCode:               "pay_in_4_upfront",
			InstallmentCount:       4,
			InitialPaymentRequired: true,
			Channel:                bounds.channel,
			Schedule: model.FinancingSchedule{Installments: []model.FinancingScheduleEntry{
				{Sequence: 1, DueKind: model.AtPurchaseFinancingDue},
				{Sequence: 2, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 1},
				{Sequence: 3, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 2},
				{Sequence: 4, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 3},
			}},
			CommissionAtIssueBPS: rate.RateBPS,
			CommissionMinBPS:     min(bounds.min, rate.RateBPS),
			CommissionMaxBPS:     max(bounds.max, rate.RateBPS),
			CommissionPolicy:     model.AgreementPolicyRef(policies.commissionRef),
			SettlementPolicy:     model.AgreementPolicyRef(policies.settlementRef),
			SettlementSchedule:   policymanagementuc.SettlementAgreementTerms(issuedSchedule),
		})
	}

	require.NoError(t, terms.Validate())

	raw, err := json.Marshal(terms)
	require.NoError(t, err)

	return raw
}

func TestNewRequiresAgreementAndBothHistoricalEvaluators(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	var nilAgreement *signedFixtureRepo
	var nilPolicies *fakePolicies

	for _, tc := range []struct {
		name                 string
		agreement            AgreementRepository
		current              PolicyResolver
		historicalCommission HistoricalCommissionEvaluator
		historicalSettlement HistoricalSettlementEvaluator
		wantError            string
	}{
		{
			name: "missing agreement", current: h.policies, historicalCommission: h.policies,
			historicalSettlement: h.policies, wantError: "agreement repository",
		},
		{
			name: "typed nil agreement", agreement: nilAgreement, current: h.policies, historicalCommission: h.policies,
			historicalSettlement: h.policies, wantError: "agreement repository",
		},
		{
			name: "missing current evaluator", agreement: h.agreement, historicalCommission: h.policies,
			historicalSettlement: h.policies, wantError: "current policy resolver",
		},
		{
			name: "missing historical commission", agreement: h.agreement, current: h.policies,
			historicalSettlement: h.policies, wantError: "historical commission evaluator",
		},
		{
			name: "typed nil historical commission", agreement: h.agreement, current: h.policies,
			historicalCommission: nilPolicies, historicalSettlement: h.policies, wantError: "historical commission evaluator",
		},
		{
			name: "missing historical settlement", agreement: h.agreement, current: h.policies,
			historicalCommission: h.policies, wantError: "historical settlement evaluator",
		},
		{
			name: "typed nil historical settlement", agreement: h.agreement, current: h.policies,
			historicalCommission: h.policies, historicalSettlement: nilPolicies, wantError: "historical settlement evaluator",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uc, err := New(
				fakePool{s: h.store},
				commissionRepo{s: h.store},
				planRepo{s: h.store},
				installmentRepo{s: h.store},
				adjustmentRepo{s: h.store},
				contractRepo{s: h.store},
				merchantRepo{s: h.store},
				allocationRepo{s: h.store},
				tc.agreement,
				tc.current,
				tc.historicalCommission,
				tc.historicalSettlement,
				h.client,
				extmerchantsettlement.UnavailableRecoveryStatus{},
				h.clock,
				lognoop.New(),
				defaultSettings("test"),
			)
			require.ErrorContains(t, err, tc.wantError)
			require.Nil(t, uc)
		})
	}
}

func TestContractActivationQuoteNeverAppliesTermsOutsideSignedAgreement(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("test"))

	require.NoError(t, uc.FreezeOriginationTx(ctx, fakeTx{}, h.contract))
	h.policies.publish(
		"v2",
		`{"default_rate_bps":500,"channel_rates":{},"currency":"IRR"}`,
		settlementTwoMonths,
	)
	h.agreement.value.Status = model.ExpiredAgreementStatus

	quote, err := uc.QuoteActivation(ctx, h.contract)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(300), quote.CommissionRateBPS)
	require.Equal(t, "v1", quote.CommissionPolicy.Version)
	require.Equal(t, "v1", quote.SettlementPolicy.Version)
	require.Equal(t, []policy.Ref{quote.CommissionPolicy}, h.policies.historicalCommissionLoaded)

	h.policies.withdrawn = true
	h.agreement.value = model.Agreement{}

	replayed, err := uc.QuoteActivation(ctx, h.contract)
	require.NoError(t, err)
	require.Equal(t, quote.MerchantTransactionFeeAmountMinor(), replayed.MerchantTransactionFeeAmountMinor())
	require.Equal(t, quote.SettlementPolicy, replayed.SettlementPolicy)
	require.Equal(t, quote.CommissionPolicy, replayed.CommissionPolicy)
	require.Equal(t, 1, h.policies.calls, "retry must not resolve current policy")
}

func TestQuoteActivationWithinSignedBoundsMayPinCurrentPolicy(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	h.policies.publish(
		"v2",
		`{"default_rate_bps":325,"channel_rates":{"online":0},"currency":"IRR"}`,
		settlementAzarFifth,
	)

	uc := h.useCase(defaultSettings("test"))
	require.NoError(t, uc.FreezeOriginationTx(context.Background(), fakeTx{}, h.contract))
	got, err := uc.QuoteActivation(context.Background(), h.contract)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(325), got.CommissionRateBPS)
	require.Equal(t, "v2", got.CommissionPolicy.Version)
	require.Equal(t, "v2", got.SettlementPolicy.Version)
	require.Equal(t, []policy.Ref{got.CommissionPolicy}, h.policies.historicalCommissionLoaded)
}

func TestQuoteActivationRejectsMissingOrUnsignedAgreement(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		edit func(*harness)
		code cerr.Code
	}{
		{
			name: "missing",
			edit: func(h *harness) { h.agreement.value = model.Agreement{} },
			code: cerr.CodeResourceNotFound,
		},
		{
			name: "never accepted",
			edit: func(h *harness) { h.agreement.value.GoverningSince = nil },
			code: cerr.CodeConflict,
		},
		{
			name: "mismatched template",
			edit: func(h *harness) { h.agreement.value.TemplateVersion++ },
			code: cerr.CodeConflict,
		},
		{
			name: "same plan code but wrong plan id",
			edit: func(h *harness) {
				row := h.store.allocations[h.contract.DecisionID]
				row.FinancingPlanID = model.FinancingPlanID{1}
				h.store.allocations[h.contract.DecisionID] = row
			},
			code: cerr.CodeConflict,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, settlementAzarFifth)
			tc.edit(h)

			err := h.useCase(defaultSettings("test")).FreezeOriginationTx(context.Background(), fakeTx{}, h.contract)
			require.True(t, cerr.IsCode(err, tc.code), "%v", err)
			require.Empty(t, h.store.quotes)
			require.Zero(t, h.policies.calls, "invalid agreement must fail before payment policy selection")
		})
	}
}

func TestQuoteActivationCurrentPolicyFailureDoesNotSelectAnAlternateRate(t *testing.T) {
	t.Parallel()

	dependencyErr := errors.New("policy store temporarily unavailable")

	for _, target := range []string{"commission", "settlement"} {
		t.Run(target, func(t *testing.T) {
			h := newHarness(t, settlementAzarFifth)
			if target == "commission" {
				h.policies.currentFailure = cerr.ServiceUnavailable(dependencyErr)
			} else {
				h.policies.settlementFailure = cerr.ServiceUnavailable(dependencyErr)
			}

			err := h.useCase(defaultSettings("test")).FreezeOriginationTx(context.Background(), fakeTx{}, h.contract)
			require.ErrorIs(t, err, dependencyErr)
			require.Empty(t, h.policies.historicalCommissionLoaded)
			require.Empty(t, h.policies.historicalLoaded)
			require.Empty(t, h.store.quotes)
		})
	}
}

func TestFreezeOriginationRejectsWithdrawnPolicyWithoutIssueFallback(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	h.policies.withdrawn = true
	uc := h.useCase(defaultSettings("test"))

	err := uc.FreezeOriginationTx(context.Background(), fakeTx{}, h.contract)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	require.Empty(t, h.store.quotes)
	require.Empty(t, h.policies.historicalCommissionLoaded)
}

func TestQuoteActivationMissingHistoricalSettlementFailsClosed(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("test"))
	require.NoError(t, uc.FreezeOriginationTx(context.Background(), fakeTx{}, h.contract))
	delete(h.policies.history, h.policies.settlementRef)

	_, err := uc.QuoteActivation(context.Background(), h.contract)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	require.Equal(t, []policy.Ref{h.policies.settlementRef}, h.policies.historicalLoaded)
	require.Len(t, h.store.quotes, 1)
}
