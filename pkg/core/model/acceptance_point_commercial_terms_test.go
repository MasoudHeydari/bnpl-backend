package model

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPointCommercialTermsAreExactAndBounded(t *testing.T) {
	now := time.Unix(1770000000, 0).UTC()
	profile := MerchantProfileID{1}
	point := MerchantAcceptancePoint{ID: MerchantAcceptancePointID{1}, MerchantProfileID: profile}
	master := Agreement{
		ID:                AgreementID{1},
		AgreementType:     MerchantMasterAgreementType,
		MerchantProfileID: &profile,
		PartyType:         MerchantAgreementPartyType,
		GoverningSince:    &now,
		Status:            ActiveAgreementStatus,
	}
	schedule := FinancingSchedule{Installments: []FinancingScheduleEntry{
		{Sequence: 1, DueKind: AtPurchaseFinancingDue},
		{Sequence: 2, DueKind: MonthsAfterPurchaseFinancingDue, Months: 1},
	}}
	rawSchedule, err := json.Marshal(schedule)
	require.NoError(t, err)

	plan := FinancingPlanVersion{
		ID: FinancingPlanVersionID{1}, PlanID: FinancingPlanID{1}, Version: 1,
		InstallmentCount: 2, InitialPaymentRequired: true, ScheduleJSON: rawSchedule, PublishedAt: &now,
	}
	settlement := []AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 5, ShareBPS: 10000}}
	limits := PointPurchaseLimits{Currency: IRRCurrency, MaxPurchaseAmountMinor: 5000, MaxRepaymentTenureMonths: 12, EnableInstallments: true, ProvisioningPolicy: AgreementPolicyRef{ID: "provisioning", Version: "1"}}
	row := MerchantAgreementCommercialRow{
		PointLimits: &limits,
		PlanID:      plan.PlanID, PlanVersionID: plan.ID, PlanVersion: plan.Version, PlanCode: "test_plan",
		InstallmentCount: 2, InitialPaymentRequired: true, Schedule: schedule,
		Channel: PaymentLinkPurchaseChannel, CommissionAtIssueBPS: 200, CommissionMinBPS: 100, CommissionMaxBPS: 300,
		CommissionPolicy: AgreementPolicyRef{ID: "commission", Version: "v1"},
		SettlementPolicy: AgreementPolicyRef{ID: "settlement", Version: "v1"}, SettlementSchedule: settlement,
	}
	terms, err := json.Marshal(MerchantAgreementTerms{Schema: AgreementSnapshotVersion, Currency: IRRCurrency, Rows: []MerchantAgreementCommercialRow{row}})
	require.NoError(t, err)

	annex := Agreement{
		ID: AgreementID{2}, AgreementType: AcceptancePointCommercialAnnexAgreementType,
		MerchantProfileID: &profile, AcceptancePointID: &point.ID, MasterAgreementID: &master.ID,
		GoverningSince: &now, Status: ActiveAgreementStatus, TermsSnapshot: terms,
	}
	check := PointCommercialCheck{
		Point: point, Master: master, Plan: plan, At: now,
		PlanGrant: PointPlanEligibility{MerchantProfileID: profile, AcceptancePointID: point.ID, PlanVersionID: plan.ID, Status: ApprovedEligibilityStatus},
		ChannelGrant: PointChannelEligibility{
			MerchantProfileID: profile, AcceptancePointID: point.ID, Channel: PaymentLinkPurchaseChannel, Status: ApprovedEligibilityStatus,
		},
		Current: PointFinancialTerms{
			PurchaseLimits:    limits,
			AcceptancePointID: point.ID, Currency: IRRCurrency, CommissionBPS: 300,
			CommissionPolicy: AgreementPolicyRef{ID: "commission", Version: "v2"},
			SettlementPolicy: AgreementPolicyRef{ID: "settlement", Version: "v2"}, SettlementSchedule: settlement,
		},
	}

	effective, err := annex.RequirePointCommercialTerms(check)
	require.NoError(t, err)
	require.Equal(t, row, effective)

	for name, change := range map[string]func(*PointCommercialCheck){
		"sibling plan grant": func(c *PointCommercialCheck) { c.PlanGrant.AcceptancePointID = MerchantAcceptancePointID{2} },
		"revoked channel":    func(c *PointCommercialCheck) { c.ChannelGrant.Status = RevokedEligibilityStatus },
		"not payment link":   func(c *PointCommercialCheck) { c.ChannelGrant.Channel = POSPurchaseChannel },
		"new plan version": func(c *PointCommercialCheck) {
			c.Plan.ID = FinancingPlanVersionID{2}
			c.PlanGrant.PlanVersionID = c.Plan.ID
		},
		"sibling terms":     func(c *PointCommercialCheck) { c.Current.AcceptancePointID = MerchantAcceptancePointID{2} },
		"merchant default":  func(c *PointCommercialCheck) { c.Current.AcceptancePointID = MerchantAcceptancePointID{} },
		"higher commission": func(c *PointCommercialCheck) { c.Current.CommissionBPS = 301 },
		"other settlement": func(c *PointCommercialCheck) {
			c.Current.SettlementSchedule = []AgreementSettlementTerm{{MonthOffset: 2, DayOfMonth: 5, ShareBPS: 10000}}
		},
		"no current provisioning": func(c *PointCommercialCheck) { c.Current.PurchaseLimits = PointPurchaseLimits{} },
		"inactive master":         func(c *PointCommercialCheck) { c.Master.Status = SuspendedAgreementStatus },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := check
			change(&candidate)
			_, err := annex.RequirePointCommercialTerms(candidate)
			require.ErrorIs(t, err, ErrPointTermsNotCovered)
		})
	}

	t.Run("offer freeze", func(t *testing.T) {
		verifyPointOfferFreeze(t, annex, check)
	})

	t.Run("draft freezes exact point terms without granting authority", func(t *testing.T) {
		draft := annex
		draft.Status, draft.GoverningSince, draft.TermsSnapshot = DraftAgreementStatus, nil, nil
		input := check
		input.Point.Status = PendingReadinessAcceptancePointStatus
		input.Current.SettlementSchedule = append([]AgreementSettlementTerm(nil), check.Current.SettlementSchedule...)
		currentPlan := FinancingPlan{ID: plan.PlanID, Code: row.PlanCode, Status: ActiveFinancingPlanStatus, CurrentVersion: plan.Version}
		frozen, err := draft.FreezePointAnnexTerms(input, currentPlan)
		require.NoError(t, err)
		require.Equal(t, input.Current.CommissionBPS, frozen.Rows[0].CommissionMinBPS)
		require.Equal(t, input.Current.CommissionBPS, frozen.Rows[0].CommissionMaxBPS)
		require.Equal(t, input.Current.SettlementPolicy, frozen.Rows[0].SettlementPolicy)
		require.Equal(t, input.Current.PurchaseLimits, *frozen.Rows[0].PointLimits)
		input.Current.SettlementSchedule[0].DayOfMonth++
		require.Equal(t, settlement, frozen.Rows[0].SettlementSchedule)
		_, err = draft.RequirePointCommercialTerms(input)
		require.ErrorIs(t, err, ErrPointTermsNotCovered)

		input.Point.Status = ActiveAcceptancePointStatus
		activeDraft, err := draft.FreezePointAnnexTerms(input, currentPlan)
		require.NoError(t, err)
		require.Equal(t, input.Plan.ID, activeDraft.Rows[0].PlanVersionID)

		input.Point.Status = SuspendedAcceptancePointStatus
		_, err = draft.FreezePointAnnexTerms(input, currentPlan)
		require.ErrorIs(t, err, ErrPointTermsNotCovered)
		input.Point.Status = PendingReadinessAcceptancePointStatus
		currentPlan.CurrentVersion++
		_, err = draft.FreezePointAnnexTerms(input, currentPlan)
		require.ErrorIs(t, err, ErrPointTermsNotCovered)
	})

	annex.Status = DraftAgreementStatus
	_, err = annex.RequirePointCommercialTerms(check)
	require.ErrorIs(t, err, ErrPointTermsNotCovered)
}
