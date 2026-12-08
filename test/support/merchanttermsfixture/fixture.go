// Package merchanttermsfixture creates typed, synthetic terms for checkout tests.
package merchanttermsfixture

import (
	"encoding/json"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ScheduleJSON returns the existing evaluator's canonical schedule.
func ScheduleJSON(kind model.CreditKind, count int, initialPayment bool) json.RawMessage {
	schedule, err := model.DefaultFinancingSchedule(kind, count, initialPayment)
	if err != nil {
		panic(err)
	}

	out, err := json.Marshal(schedule)
	if err != nil {
		panic(err)
	}

	return out
}

// Row creates a signed-plan test fixture for one plan/channel.
func Row(plan model.FinancingPlan, version model.FinancingPlanVersion, channel model.PurchaseChannel) model.MerchantAgreementCommercialRow {
	schedule, err := version.Schedule()
	if err != nil {
		panic(err)
	}

	return model.MerchantAgreementCommercialRow{
		PlanID: plan.ID, PlanVersionID: version.ID, PlanVersion: version.Version,
		PlanCode: plan.Code, InstallmentCount: version.InstallmentCount, Schedule: schedule,
		InitialPaymentRequired: version.InitialPaymentRequired, Channel: channel,
		CommissionAtIssueBPS: 200, CommissionMinBPS: 200, CommissionMaxBPS: 200,
		CommissionPolicy:   model.AgreementPolicyRef{ID: "synthetic-commission", Version: "1"},
		SettlementPolicy:   model.AgreementPolicyRef{ID: "synthetic-settlement", Version: "1"},
		SettlementSchedule: []model.AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 10, ShareBPS: 10000}},
	}
}

// TermsJSON returns typed synthetic legal terms.
func TermsJSON(currency model.Currency, rows ...model.MerchantAgreementCommercialRow) json.RawMessage {
	snapshot := model.MerchantAgreementTerms{Schema: model.AgreementSnapshotVersion, Currency: currency, Rows: rows}
	if err := snapshot.Validate(); err != nil {
		panic(err)
	}

	raw, err := json.Marshal(snapshot)
	if err != nil {
		panic(err)
	}

	return raw
}
