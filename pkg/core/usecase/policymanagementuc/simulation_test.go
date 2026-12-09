package policymanagementuc

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	merchantprovisioningv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type stubPool struct{ repo.Pool }

type stubPolicies struct{ repo.ManagedPolicy }

type stubDecisions struct{ repo.Decision }

func newSimulationUseCase(t *testing.T) *UseCase {
	t.Helper()

	registry, err := dynamicpolicy.NewRegistry(
		merchantprovisioningv1.Family(),
		initialcreditlimit.Family(),
		reminderv1.Family(),
		configuredcheckout.Family(),
		collectionsv3.Family(),
		merchantcommission.Family(),
		customerfinancingfee.Family(),
		merchantsettlement.Family(),
	)
	require.NoError(t, err)

	tehran, err := time.LoadLocation("Asia/Tehran")
	require.NoError(t, err)

	uc, err := New(
		stubPool{},
		stubPolicies{},
		stubDecisions{},
		adapterclock.NewFixed(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), tehran),
		registry,
	)
	require.NoError(t, err)

	return uc
}

func facts(t *testing.T, values map[string]any) map[string]json.RawMessage {
	t.Helper()

	out := make(map[string]json.RawMessage, len(values))

	for name, value := range values {
		raw, err := json.Marshal(value)
		require.NoError(t, err)

		out[name] = raw
	}

	return out
}

func TestSimulateCheckoutReturnsTerms(t *testing.T) {
	uc := newSimulationUseCase(t)

	result, err := uc.Simulate(configuredcheckout.FamilyCode, SimulationInput{
		Facts: facts(t, map[string]any{
			"credit_kind":            "pay_in_installments",
			"currency":               "IRR",
			"requested_amount_minor": 1000,
		}),
		Configuration: json.RawMessage(`{"credit_kind":"pay_in_installments","financing_plan_codes":["pay_in_4_upfront"],"decision_ttl_seconds":600,"initial_payment_window_seconds":300,"max_financed_amount_minor":5000000,"grace_period_days":3,"reminder_lead_days":2}`),
	})
	require.NoError(t, err)
	require.Equal(t, configuredcheckout.FamilyCode, result.Family)
	require.Equal(t, SimulationModeCheckout, result.Mode)
	require.True(t, result.Matched)
	require.NotEmpty(t, result.Output)
	require.Len(t, result.Examined, 1)

	var out checkoutSimulationOutput

	require.NoError(t, json.Unmarshal(result.Output, &out))
	require.Equal(t, []string{"pay_in_4_upfront"}, out.FinancingPlanCodes)
	require.EqualValues(t, 600, out.DecisionTTLSeconds)
	require.EqualValues(t, 5000000, out.MaxFinancedAmountMinor)
}

func TestSimulateCheckoutImplicitKindMismatchDoesNotMatch(t *testing.T) {
	uc := newSimulationUseCase(t)

	result, err := uc.Simulate(configuredcheckout.FamilyCode, SimulationInput{
		Facts: facts(t, map[string]any{
			"credit_kind":            "pay_next_month",
			"currency":               "IRR",
			"requested_amount_minor": 1000,
		}),
		Configuration: json.RawMessage(`{"credit_kind":"pay_in_installments","financing_plan_codes":["pay_in_4_upfront"],"decision_ttl_seconds":600,"initial_payment_window_seconds":300,"max_financed_amount_minor":5000000,"grace_period_days":3,"reminder_lead_days":2}`),
	})
	require.NoError(t, err)
	require.False(t, result.Matched)
	require.Empty(t, result.Output)
}

func TestSimulateInitialCreditApproves(t *testing.T) {
	uc := newSimulationUseCase(t)

	result, err := uc.Simulate(initialcreditlimit.FamilyCode, SimulationInput{
		Facts: facts(t, map[string]any{
			"credit_kind":      "pay_in_installments",
			"currency":         "IRR",
			"allocation_scope": "individual",
		}),
		Configuration: json.RawMessage(`{"default_amount_minor":1000,"max_amount_minor":2000,"valid_days":30}`),
	})
	require.NoError(t, err)
	require.Equal(t, SimulationModeInitialCredit, result.Mode)
	require.True(t, result.Matched)
	require.True(t, result.Approved)

	var out initialCreditSimulationOutput

	require.NoError(t, json.Unmarshal(result.Output, &out))
	require.EqualValues(t, 1000, out.DefaultAmountMinor)
	require.EqualValues(t, 30*24*3600, out.ValidForSeconds)
}

func TestSimulateCollectionsUsesBusinessLocation(t *testing.T) {
	uc := newSimulationUseCase(t)

	result, err := uc.Simulate(collectionsv3.FamilyCode, SimulationInput{
		Configuration: json.RawMessage(`{"default_after_days":30,"late_fee_rate_numerator":500}`),
	})
	require.NoError(t, err)
	require.Equal(t, SimulationModeCollections, result.Mode)
	require.True(t, result.Matched)

	var out collectionsSimulationOutput

	require.NoError(t, json.Unmarshal(result.Output, &out))
	require.Equal(t, "Asia/Tehran", out.BusinessLocation)
	require.EqualValues(t, 30, out.DefaultAfterDays)
}

func TestSimulateReminderReturnsHours(t *testing.T) {
	uc := newSimulationUseCase(t)

	result, err := uc.Simulate(reminderv1.FamilyCode, SimulationInput{
		Configuration: json.RawMessage(`{"pre_due_hour":9,"due_today_hour":10,"grace_hour":11}`),
	})
	require.NoError(t, err)
	require.Equal(t, SimulationModeRepaymentReminder, result.Mode)
	require.True(t, result.Matched)

	var out reminderSimulationOutput

	require.NoError(t, json.Unmarshal(result.Output, &out))
	require.Equal(t, reminderSimulationOutput{PreDueHour: 9, DueTodayHour: 10, GraceHour: 11}, out)
}

func TestSimulateUnknownFactIsRejected(t *testing.T) {
	uc := newSimulationUseCase(t)

	_, err := uc.Simulate(reminderv1.FamilyCode, SimulationInput{
		Facts:         facts(t, map[string]any{"nope": 1}),
		Configuration: json.RawMessage(`{"pre_due_hour":9,"due_today_hour":10,"grace_hour":11}`),
	})
	require.Error(t, err)
}

func TestSimulateMerchantCommissionReturnsRate(t *testing.T) {
	uc := newSimulationUseCase(t)

	result, err := uc.Simulate(merchantcommission.FamilyCode, SimulationInput{
		Facts: facts(t, map[string]any{
			"purchase_channel": "pos",
		}),
		Configuration: json.RawMessage(`{"default_rate_bps":1000,"channel_rates":{"pos":800},"currency":"IRR"}`),
	})
	require.NoError(t, err)
	require.Equal(t, SimulationModeMerchantCommission, result.Mode)
	require.True(t, result.Matched)

	var out merchantcommission.Evaluation
	require.NoError(t, json.Unmarshal(result.Output, &out))
	require.EqualValues(t, 800, out.RateBPS)
}

func TestSimulateCustomerFinancingFeeReturnsRate(t *testing.T) {
	uc := newSimulationUseCase(t)

	result, err := uc.Simulate(customerfinancingfee.FamilyCode, SimulationInput{
		Facts: facts(t, map[string]any{
			"installment_order": 2,
		}),
		Configuration: json.RawMessage(`{"first_installment_rate_bps":0,"subsequent_installment_rate_bps":250,"currency":"IRR"}`),
	})
	require.NoError(t, err)
	require.Equal(t, SimulationModeCustomerFinancingFee, result.Mode)
	require.True(t, result.Matched)

	var out customerfinancingfee.Evaluation
	require.NoError(t, json.Unmarshal(result.Output, &out))
	require.EqualValues(t, 250, out.RateBPS)
}

func TestSimulateMerchantSettlementReturnsSchedule(t *testing.T) {
	uc := newSimulationUseCase(t)

	result, err := uc.Simulate(merchantsettlement.FamilyCode, SimulationInput{
		Facts: facts(t, map[string]any{
			"activation_at": "2025-11-06T15:30:00+03:30",
		}),
		Configuration: json.RawMessage(`{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`),
	})
	require.NoError(t, err)
	require.Equal(t, SimulationModeMerchantSettlement, result.Mode)
	require.True(t, result.Matched)

	var out merchantsettlement.Evaluation
	require.NoError(t, json.Unmarshal(result.Output, &out))
	require.Len(t, out.Items, 1)
	require.EqualValues(t, 10000, out.Items[0].ShareBPS)
}

func TestMerchantSettlementActivationDateIsNotAnAssignmentFact(t *testing.T) {
	uc := newSimulationUseCase(t)
	family, ok := uc.registry.Family(merchantsettlement.FamilyCode)
	require.True(t, ok)
	require.NotContains(t, family.Fields, "activation_at")

	input := SimulationInput{
		Facts: facts(t, map[string]any{
			"activation_at": "not-a-date",
		}),
		Configuration: json.RawMessage(`{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`),
	}
	_, err := uc.Simulate(merchantsettlement.FamilyCode, input)
	require.ErrorContains(t, err, "activation_at must be RFC3339")

	input.Conditions = json.RawMessage(`{"field":"activation_at","operator":"eq","value":"2025-11-06T15:30:00+03:30"}`)
	_, err = uc.Simulate(merchantsettlement.FamilyCode, input)
	require.ErrorContains(t, err, "activation_at")
}

func TestFamiliesExposeComposition(t *testing.T) {
	uc := newSimulationUseCase(t)

	for _, family := range uc.Families() {
		require.NotEmpty(t, family.Composition, family.Code)
	}
}
