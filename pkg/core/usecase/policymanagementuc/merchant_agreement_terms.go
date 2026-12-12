package policymanagementuc

import (
	"context"
	"errors"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// SettlementAgreementTerms converts evaluated rules into the signed relative
// schedule, deliberately excluding purchase-specific due dates.
func SettlementAgreementTerms(evaluated merchantsettlement.Evaluation) []model.AgreementSettlementTerm {
	out := make([]model.AgreementSettlementTerm, 0, len(evaluated.Items))
	for _, item := range evaluated.Items {
		out = append(out, model.AgreementSettlementTerm{MonthOffset: item.MonthOffset, DayOfMonth: item.DayOfMonth, ShareBPS: item.ShareBPS})
	}

	return out
}

// RequireMerchantAgreementTerms fails closed before a new origination whenever
// currently configured financial policies are outside the signed offer. This
// governs new decisions only, never repayment or financial reconciliation.
func (r *Runtime) RequireMerchantAgreementTerms(
	ctx context.Context, tx repo.Tx, agreement model.Agreement,
	channel model.PurchaseChannel, currency model.Currency, version model.FinancingPlanVersion,
) error {
	row, err := agreement.RequireMerchantPlan(channel, currency, version)
	if err != nil {
		return cerr.Conflict(err)
	}

	if agreement.MerchantProfileID == nil || agreement.MerchantProfileID.IsZero() {
		return cerr.Conflict(errors.New("merchant agreement is not attributable to a merchant profile"))
	}

	return r.requireSignedFinancialTerms(
		ctx,
		tx,
		*agreement.MerchantProfileID,
		row,
		currency,
		r.clock.Now(),
	)
}

func (r *Runtime) requireSignedFinancialTerms(
	ctx context.Context, tx repo.Tx, merchantID model.MerchantProfileID,
	row model.MerchantAgreementCommercialRow, currency model.Currency, at time.Time,
) error {
	commission, _, err := r.CurrentMerchantCommission(ctx, tx, MerchantCommissionQuery{
		MerchantProfileID: merchantID, PurchaseChannel: row.Channel, FinancingPlanCode: row.PlanCode,
	})
	if err != nil {
		return err
	}

	rate, err := commission.Evaluate(row.Channel)
	if err != nil {
		return err
	}

	settlement, _, err := r.CurrentMerchantSettlement(ctx, tx, MerchantSettlementQuery{
		MerchantProfileID: merchantID, FinancingPlanCode: row.PlanCode,
	})
	if err != nil {
		return err
	}

	rules, err := settlement.Evaluate(at)
	if err != nil {
		return err
	}

	if rate.Currency != currency || rate.Channel != row.Channel ||
		!row.AllowsFinancialTerms(rate.RateBPS, SettlementAgreementTerms(rules)) {
		return cerr.Conflict(errors.New("current merchant policy terms exceed the signed agreement"))
	}

	return nil
}
