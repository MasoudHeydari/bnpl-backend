package merchantadmission

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestPointReadinessNeverTreatsCommercialObservationAsActivation(t *testing.T) {
	now := time.Unix(1770000000, 0).UTC()
	merchant := model.MerchantProfile{
		ID: model.MerchantProfileID{1}, ExternalMerchantID: model.ExternalMerchantID{1},
		Status: model.ActiveMerchantStatus, CommercialStatus: model.ActiveMerchantCommercialStatus,
	}
	observed := model.SalesChannelSnapshot{
		ID: "social-1", ExternalMerchantID: merchant.ExternalMerchantID, Kind: model.SocialMediaSalesChannel,
		Status: model.ActiveSalesChannel, ReferenceVersion: "original-display",
		DestinationRevision: "same-material-destination", ObservedAt: now.Add(-time.Hour),
	}
	point, err := model.NewMerchantAcceptancePoint(model.MerchantAcceptancePointID{1}, merchant, observed.ID, observed)
	require.NoError(t, err)

	current := observed
	current.ReferenceVersion, current.ObservedAt = "changed-display", now
	facts := PointReadinessFacts{Merchant: merchant, Point: &point, Channel: &current, At: now}

	report := AssessPointReadiness(facts)
	require.Empty(t, report.MerchantBlockers)
	require.NotContains(t, report.PointBlockers, PointReadinessChannelUnavailable)
	require.NotContains(t, report.PointBlockers, PointReadinessDestinationChanged)
	require.Contains(t, report.PointBlockers, PointReadinessLegalUnconfirmed)
	require.Contains(t, report.PointBlockers, PointReadinessWorkspaceUnverified)
	require.Contains(t, report.PointBlockers, PointReadinessSettlementUnknown)
	require.Contains(t, report.PointBlockers, PointReadinessOriginationClosed)

	for _, test := range []struct {
		name   string
		mutate func(*PointReadinessFacts)
		want   PointReadinessBlocker
	}{
		{name: "unknown channel", mutate: func(f *PointReadinessFacts) { f.Channel = nil }, want: PointReadinessChannelUnknown},
		{name: "older observation", mutate: func(f *PointReadinessFacts) { f.Channel.ObservedAt = now.Add(-2 * time.Hour) }, want: PointReadinessChannelUnknown},
		{name: "foreign channel owner", mutate: func(f *PointReadinessFacts) { f.Channel.ExternalMerchantID = model.ExternalMerchantID{2} }, want: PointReadinessChannelUnavailable},
		{name: "retired channel", mutate: func(f *PointReadinessFacts) { f.Channel.Status = model.RetiredSalesChannel }, want: PointReadinessChannelUnavailable},
		{name: "material change", mutate: func(f *PointReadinessFacts) { f.Channel.DestinationRevision = "new-material" }, want: PointReadinessDestinationChanged},
		{name: "administrative channel hold", mutate: func(f *PointReadinessFacts) { f.Point.ChannelSuspended = true }, want: PointReadinessLocalDenied},
		{name: "local suspension", mutate: func(f *PointReadinessFacts) { f.Point.Status = model.SuspendedAcceptancePointStatus }, want: PointReadinessLocalDenied},
		{name: "local termination", mutate: func(f *PointReadinessFacts) { f.Point.Status = model.TerminatedAcceptancePointStatus }, want: PointReadinessLocalDenied},
		{name: "no points", mutate: func(f *PointReadinessFacts) { f.Point = nil }, want: PointReadinessPointRequired},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := facts
			snapshot, participation := current, point
			f.Channel, f.Point = &snapshot, &participation
			test.mutate(&f)
			result := AssessPointReadiness(f)
			require.Empty(t, result.MerchantBlockers)
			require.Contains(t, result.PointBlockers, test.want)
			require.Contains(t, result.PointBlockers, PointReadinessOriginationClosed)
		})
	}
}

func TestPointReadinessRetainsUnverifiedGatesWithCoveredTerms(t *testing.T) {
	now := time.Unix(1770000000, 0).UTC()
	merchant := model.MerchantProfile{
		ID: model.MerchantProfileID{1}, ExternalMerchantID: model.ExternalMerchantID{1},
		Status: model.ActiveMerchantStatus, CommercialStatus: model.ActiveMerchantCommercialStatus,
	}
	channel := model.SalesChannelSnapshot{
		ID: "shop", ExternalMerchantID: merchant.ExternalMerchantID, Kind: model.WebsiteSalesChannel,
		Status: model.ActiveSalesChannel, ReferenceVersion: "v1", DestinationRevision: "destination", ObservedAt: now,
	}
	point, err := model.NewMerchantAcceptancePoint(model.MerchantAcceptancePointID{1}, merchant, channel.ID, channel)
	require.NoError(t, err)

	master := model.Agreement{
		ID: model.AgreementID{1}, MerchantProfileID: &merchant.ID, AgreementType: model.MerchantMasterAgreementType,
		PartyType: model.MerchantAgreementPartyType, GoverningSince: &now, Status: model.ActiveAgreementStatus,
	}
	schedule := model.FinancingSchedule{Installments: []model.FinancingScheduleEntry{
		{Sequence: 1, DueKind: model.AtPurchaseFinancingDue},
		{Sequence: 2, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 1},
	}}
	scheduleJSON, err := json.Marshal(schedule)
	require.NoError(t, err)

	plan := model.FinancingPlanVersion{
		ID: model.FinancingPlanVersionID{1}, PlanID: model.FinancingPlanID{1}, Version: 1,
		InstallmentCount: 2, InitialPaymentRequired: true, ScheduleJSON: scheduleJSON, PublishedAt: &now,
	}
	settlement := []model.AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 5, ShareBPS: 10000}}
	commissionPolicy := model.AgreementPolicyRef{ID: "commission", Version: "1"}
	settlementPolicy := model.AgreementPolicyRef{ID: "settlement", Version: "1"}
	limits := model.PointPurchaseLimits{Currency: model.IRRCurrency, MaxPurchaseAmountMinor: 5000, MaxRepaymentTenureMonths: 12, EnableInstallments: true, ProvisioningPolicy: model.AgreementPolicyRef{ID: "provisioning", Version: "1"}}
	row := model.MerchantAgreementCommercialRow{
		PointLimits: &limits,
		PlanID:      plan.PlanID, PlanVersionID: plan.ID, PlanVersion: plan.Version, PlanCode: "test_plan",
		InstallmentCount: 2, InitialPaymentRequired: true, Schedule: schedule,
		Channel: model.PaymentLinkPurchaseChannel, CommissionAtIssueBPS: 200, CommissionMinBPS: 100, CommissionMaxBPS: 300,
		CommissionPolicy: commissionPolicy, SettlementPolicy: settlementPolicy, SettlementSchedule: settlement,
	}
	terms, err := json.Marshal(model.MerchantAgreementTerms{
		Schema: model.AgreementSnapshotVersion, Currency: model.IRRCurrency, Rows: []model.MerchantAgreementCommercialRow{row},
	})
	require.NoError(t, err)

	annex := model.Agreement{
		ID: model.AgreementID{2}, MerchantProfileID: &merchant.ID, AgreementType: model.AcceptancePointCommercialAnnexAgreementType,
		AcceptancePointID: &point.ID, MasterAgreementID: &master.ID, GoverningSince: &now,
		Status: model.ActiveAgreementStatus, TermsSnapshot: terms,
	}
	check := model.PointCommercialCheck{
		Point: point, Master: master, Plan: plan, At: now,
		PlanGrant: model.PointPlanEligibility{
			MerchantProfileID: merchant.ID, AcceptancePointID: point.ID, PlanVersionID: plan.ID, Status: model.ApprovedEligibilityStatus,
		},
		ChannelGrant: model.PointChannelEligibility{
			MerchantProfileID: merchant.ID, AcceptancePointID: point.ID, Channel: model.PaymentLinkPurchaseChannel,
			Status: model.ApprovedEligibilityStatus,
		},
		Current: model.PointFinancialTerms{
			PurchaseLimits:    limits,
			AcceptancePointID: point.ID, Currency: model.IRRCurrency, CommissionBPS: 200,
			CommissionPolicy: commissionPolicy, SettlementPolicy: settlementPolicy, SettlementSchedule: settlement,
		},
	}
	facts := PointReadinessFacts{Merchant: merchant, Point: &point, Channel: &channel, Annex: &annex, Terms: &check, At: now}
	report := AssessPointReadiness(facts)
	require.Empty(t, report.MerchantBlockers)
	require.ElementsMatch(t, []PointReadinessBlocker{
		PointReadinessLegalUnconfirmed, PointReadinessWorkspaceUnverified, PointReadinessSettlementUnknown, PointReadinessOriginationClosed,
	}, report.PointBlockers)

	check.PlanGrant.AcceptancePointID = model.MerchantAcceptancePointID{2}
	require.Contains(t, AssessPointReadiness(facts).PointBlockers, PointReadinessTermsUncovered)
	check.PlanGrant.AcceptancePointID = point.ID
	annex.Status = model.DraftAgreementStatus
	require.Contains(t, AssessPointReadiness(facts).PointBlockers, PointReadinessTermsUncovered)
}
