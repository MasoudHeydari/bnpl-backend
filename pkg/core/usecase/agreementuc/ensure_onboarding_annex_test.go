package agreementuc

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestOnboardingAnnexReusabilityFencesChangedFinancialTerms(t *testing.T) {
	h, legal := pointCheckoutLegalFixture(t)
	agreement := h.agreements.agreements[legal.Annex.ID]
	snapshot := pointAnnexDraftSnapshot{ApprovalRevision: 1, MerchantAgreementTerms: model.MerchantAgreementTerms{
		Schema: model.AgreementSnapshotVersion, Currency: model.IRRCurrency,
		Rows: []model.MerchantAgreementCommercialRow{{
			PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID{1}, PlanVersion: 1, PlanCode: "test_plan",
			InstallmentCount: 2, InitialPaymentRequired: true,
			Schedule: model.FinancingSchedule{Installments: []model.FinancingScheduleEntry{{Sequence: 1, DueKind: model.AtPurchaseFinancingDue}, {Sequence: 2, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 1}}},
			Channel:  model.PaymentLinkPurchaseChannel, CommissionAtIssueBPS: 200, CommissionMinBPS: 200, CommissionMaxBPS: 200,
			CommissionPolicy: model.AgreementPolicyRef{ID: "commission", Version: "1"}, SettlementPolicy: model.AgreementPolicyRef{ID: "settlement", Version: "1"},
			SettlementSchedule: []model.AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 5, ShareBPS: 10000}},
			PointLimits:        &model.PointPurchaseLimits{Currency: model.IRRCurrency, MaxPurchaseAmountMinor: 5_000_000_000, MaxRepaymentTenureMonths: 12, EnableInstallments: true, ProvisioningPolicy: model.AgreementPolicyRef{ID: "provisioning", Version: "1"}},
		}},
	}}
	raw, err := json.Marshal(snapshot)
	require.NoError(t, err)
	agreement.TermsSnapshot = raw
	require.NoError(t, snapshot.Validate())
	for _, tc := range []struct {
		name   string
		change func(*onboardingAnnexGeneration, *model.Agreement)
		want   bool
	}{
		{"unchanged", func(*onboardingAnnexGeneration, *model.Agreement) {}, true},
		{"policy provenance only", func(g *onboardingAnnexGeneration, _ *model.Agreement) { g.Terms.Rows[0].CommissionPolicy.Version = "2" }, true},
		{"material fee change", func(g *onboardingAnnexGeneration, _ *model.Agreement) { g.Terms.Rows[0].CommissionAtIssueBPS = 210 }, false},
		{"material schedule change", func(g *onboardingAnnexGeneration, _ *model.Agreement) {
			g.Terms.Rows[0].SettlementSchedule[0].DayOfMonth++
		}, false},
		{"approval change", func(g *onboardingAnnexGeneration, _ *model.Agreement) { g.Terms.ApprovalRevision++ }, false},
		{"new plan version", func(g *onboardingAnnexGeneration, _ *model.Agreement) {
			g.Terms.Rows[0].PlanVersionID = model.FinancingPlanVersionID{2}
		}, false},
		{"expired", func(_ *onboardingAnnexGeneration, a *model.Agreement) { at := h.now.Add(-time.Second); a.ValidTo = &at }, false},
		{"stricter safety limit", func(g *onboardingAnnexGeneration, _ *model.Agreement) {
			g.Terms.Rows[0].PointLimits.MaxPurchaseAmountMinor--
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var generation onboardingAnnexGeneration
			generation.HeadID = agreement.ID
			require.NoError(t, json.Unmarshal(raw, &generation.Terms))
			current := agreement
			tc.change(&generation, &current)
			require.Equal(t, tc.want, reusableOnboardingAnnex(current, generation, h.now))
			require.Equal(t, raw, []byte(current.TermsSnapshot), "historical accepted terms remain unchanged")
		})
	}
}
