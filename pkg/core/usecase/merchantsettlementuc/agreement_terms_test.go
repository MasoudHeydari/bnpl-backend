package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

type signedFixtureRepo struct {
	repo.Agreement
	value model.Agreement
}

type signedFixtureQuery struct {
	repo.AgreementTxQueryer
	value model.Agreement
}

func (s signedFixtureRepo) Tx(repo.Tx) repo.AgreementTxQueryer {
	return signedFixtureQuery{value: s.value}
}

func (s signedFixtureQuery) GetByID(_ context.Context, id model.AgreementID) (model.Agreement, error) {
	if s.value.ID != id {
		return model.Agreement{}, notFound()
	}

	return s.value, nil
}

type signedFixtureCommission struct {
	ref   policy.Ref
	value merchantcommission.Policy
}

func (s signedFixtureCommission) HistoricalMerchantCommission(_ context.Context, _ repo.Queryer, ref policy.Ref) (merchantcommission.Evaluator, error) {
	if s.ref != ref {
		return nil, notFound()

	}

	return s.value, nil
}

func TestContractActivationQuoteNeverAppliesTermsOutsideSignedAgreement(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	uc := h.useCase(defaultSettings("test"))
	h.contract.AgreementID = model.AgreementID{1}
	theIssuedCommission := signedFixtureCommission{ref: h.policies.commissionRef, value: h.policies.commission}
	issuedSchedule, err := h.policies.settlement.Evaluate(h.clock.Now())
	require.NoError(t, err)

	row := model.MerchantAgreementCommercialRow{
		PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID{1}, PlanVersion: 1,
		PlanCode: h.contract.FinancingPlanCode, InstallmentCount: 2, InitialPaymentRequired: true, Channel: model.POSPurchaseChannel,
		Schedule: model.FinancingSchedule{Installments: []model.FinancingScheduleEntry{
			{Sequence: 1, DueKind: model.AtPurchaseFinancingDue},
			{Sequence: 2, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 1},
		}},
		CommissionAtIssueBPS: 300, CommissionMinBPS: 250, CommissionMaxBPS: 350,
		CommissionPolicy:   model.AgreementPolicyRef(h.policies.commissionRef),
		SettlementPolicy:   model.AgreementPolicyRef(h.policies.settlementRef),
		SettlementSchedule: policymanagementuc.SettlementAgreementTerms(issuedSchedule),
	}
	raw, err := json.Marshal(model.MerchantAgreementTerms{
		Schema: model.AgreementSnapshotVersion, Currency: model.IRRCurrency, Rows: []model.MerchantAgreementCommercialRow{row},
	})
	require.NoError(t, err)
	require.NoError(t, uc.WithAgreementTerms(signedFixtureRepo{value: model.Agreement{
		ID: h.contract.AgreementID, MerchantProfileID: &h.contract.MerchantProfileID,
		AgreementType: model.MerchantCooperationAgreementType, TermsSnapshot: raw,
	}}, theIssuedCommission))

	// The contract was already originated under the agreement. Both current
	// managed policies now conflict, so its first pin uses the exact accepted
	// historical terms rather than applying the change or blocking repayment.
	h.policies.publish("v2", `{"default_rate_bps":500,"channel_rates":{},"currency":"IRR"}`, settlementTwoMonths)
	quote, err := uc.QuoteActivation(ctx, h.contract)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(300), quote.CommissionRateBPS)
	require.Equal(t, "v1", quote.CommissionPolicy.Version)
	require.Equal(t, "v1", quote.SettlementPolicy.Version)

	h.policies.withdrawn = true
	replayed, err := uc.QuoteActivation(ctx, h.contract)
	require.NoError(t, err)
	require.Equal(t, quote.MerchantTransactionFeeAmountMinor(), replayed.MerchantTransactionFeeAmountMinor())
	require.Equal(t, quote.SettlementPolicy, replayed.SettlementPolicy)
}
