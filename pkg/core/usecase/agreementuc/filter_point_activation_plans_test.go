package agreementuc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

type activationTermsByPlan struct {
	unavailable error
	terms       model.PointFinancialTerms
}

func (s activationTermsByPlan) CurrentPointFinancialTerms(_ context.Context, _ repo.Tx, _ model.MerchantAcceptancePoint, code string) (model.PointFinancialTerms, []policymanagementuc.EvidenceInput, error) {
	if code == "unavailable" {
		return model.PointFinancialTerms{}, nil, s.unavailable
	}
	return s.terms, []policymanagementuc.EvidenceInput{{Family: "merchant_commission"}}, nil
}

func TestFilterPointActivationPlansDoesNotChooseOrHideBrokenPolicy(t *testing.T) {
	for _, tc := range []struct {
		name        string
		unavailable error
		wantError   bool
	}{
		{"missing policy", dynamicpolicy.ErrNotConfigured, false},
		{"broken policy", errors.New("policy read failed"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, tx := t.Context(), fakeTx{}
			point := model.MerchantAcceptancePoint{ID: model.MerchantAcceptancePointID{1}}
			plans := mock.NewFinancingPlan(t)
			q := mock.NewFinancingPlanTxQueryer(t)
			plans.EXPECT().Tx(tx).Return(q).Once()
			first := model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID{1}}
			second := model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{2}, PlanVersionID: model.FinancingPlanVersionID{2}}
			now := time.Now().UTC()
			schedule, err := json.Marshal(model.FinancingSchedule{Installments: []model.FinancingScheduleEntry{{Sequence: 1, DueKind: model.AtPurchaseFinancingDue}, {Sequence: 2, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 1}}})
			require.NoError(t, err)
			var locked []model.FinancingPlan
			var versions []model.FinancingPlanVersion
			for i, choice := range []model.PointActivationPlanSelection{first, second} {
				code := "healthy"
				if i == 1 {
					code = "unavailable"
				}
				locked = append(locked, model.FinancingPlan{ID: choice.PlanID, Code: code, CreditKind: model.PayInInstallmentsCreditKind, Status: model.ActiveFinancingPlanStatus, CurrentVersion: 1})
				versions = append(versions, model.FinancingPlanVersion{ID: choice.PlanVersionID, PlanID: choice.PlanID, Version: 1, InstallmentCount: 2, InitialPaymentRequired: true, ScheduleJSON: schedule, PublishedAt: &now})
			}
			q.EXPECT().LockByIDs(ctx, []model.FinancingPlanID{first.PlanID, second.PlanID}).Return(locked, nil).Once()
			q.EXPECT().GetVersionsByIDs(ctx, []model.FinancingPlanVersionID{first.PlanVersionID, second.PlanVersionID}).Return(versions, nil).Once()
			terms := model.PointFinancialTerms{AcceptancePointID: point.ID, Currency: model.IRRCurrency, PurchaseLimits: model.PointPurchaseLimits{Currency: model.IRRCurrency, MaxPurchaseAmountMinor: 100000, MaxRepaymentTenureMonths: 12, EnableInstallments: true, ProvisioningPolicy: model.AgreementPolicyRef{ID: "provisioning", Version: "1"}}}
			out, err := FilterPointActivationPlans(ctx, tx, PointAnnexDraftSources{Plans: plans, Policies: activationTermsByPlan{unavailable: tc.unavailable, terms: terms}}, point, []model.PointActivationPlanSelection{second, first})
			if tc.wantError {
				require.ErrorIs(t, err, tc.unavailable)
				require.Empty(t, out)
				return
			}
			require.NoError(t, err)
			require.Equal(t, []model.PointActivationPlanSelection{first}, out)
		})
	}
}

func (s activationTermsByPlan) ForPointRead(repo.Tx) policymanagementuc.PointCommercialPolicies {
	return s
}
