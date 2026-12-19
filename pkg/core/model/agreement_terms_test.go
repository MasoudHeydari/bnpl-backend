package model

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMerchantAgreementBindsPolicyBoundsAndMaterialPlanTerms(t *testing.T) {
	plan, version := FinancingPlanID{1}, FinancingPlanVersionID{1}
	published := time.Date(
		2026,
		time.December,
		8,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	schedule := FinancingSchedule{Installments: []FinancingScheduleEntry{
		{Sequence: 1, DueKind: AtPurchaseFinancingDue},
		{Sequence: 2, DueKind: MonthsAfterPurchaseFinancingDue, Months: 1},
	}}
	rawSchedule, err := json.Marshal(schedule)
	require.NoError(t, err)
	settlement := []AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 5, ShareBPS: 10000}}
	row := MerchantAgreementCommercialRow{
		PlanID: plan, PlanVersionID: version, PlanVersion: 1, PlanCode: "test_plan",
		InstallmentCount: 2, InitialPaymentRequired: true, Schedule: schedule,
		Channel: OnlinePurchaseChannel, CommissionAtIssueBPS: 200, CommissionMinBPS: 100, CommissionMaxBPS: 300,
		CommissionPolicy:   AgreementPolicyRef{ID: "commission", Version: "v1"},
		SettlementSchedule: settlement, SettlementPolicy: AgreementPolicyRef{ID: "settlement", Version: "v1"},
	}
	raw, err := json.Marshal(MerchantAgreementTerms{Schema: AgreementSnapshotVersion, Currency: IRRCurrency, Rows: []MerchantAgreementCommercialRow{row}})
	require.NoError(t, err)
	a := Agreement{AgreementType: MerchantCooperationAgreementType, TermsSnapshot: raw}
	sameMaterialRevision := FinancingPlanVersion{ID: FinancingPlanVersionID{2}, PlanID: plan, Version: 2,
		InstallmentCount: 2, InitialPaymentRequired: true, ScheduleJSON: rawSchedule, PublishedAt: &published}
	permitted, err := a.RequireMerchantPlan(OnlinePurchaseChannel, IRRCurrency, sameMaterialRevision)
	require.NoError(t, err)
	require.Equal(t, version, permitted.PlanVersionID)
	require.True(t, permitted.AllowsFinancialTerms(300, settlement))
	require.False(t, permitted.AllowsFinancialTerms(301, settlement))
	require.False(t, permitted.AllowsFinancialTerms(150, []AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 8, ShareBPS: 10000}}))

	_, err = a.RequireMerchantPlan(POSPurchaseChannel, IRRCurrency, sameMaterialRevision)
	require.Error(t, err)
	_, err = a.RequireMerchantPlan(OnlinePurchaseChannel, USDCurrency, sameMaterialRevision)
	require.Error(t, err)

	schedule.Installments[1].Months = 2
	sameMaterialRevision.ScheduleJSON, err = json.Marshal(schedule)
	require.NoError(t, err)
	_, err = a.RequireMerchantPlan(OnlinePurchaseChannel, IRRCurrency, sameMaterialRevision)
	require.Error(t, err, "same plan code is not proof of equivalent repayment terms")
}
