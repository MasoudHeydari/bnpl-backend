package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"
)

// ErrPointTermsNotCovered signals a point policy does not fit its own accepted
// Annex. It is a new-purchase result, never a historical settlement decision.
var ErrPointTermsNotCovered = errors.New("acceptance point commercial terms are not covered")

// PointPlanEligibility is BNPL-owned approval for a specific published plan
// version, not approval for every plan version or another point.
type PointPlanEligibility struct {
	MerchantProfileID MerchantProfileID
	AcceptancePointID MerchantAcceptancePointID
	PlanVersionID     FinancingPlanVersionID
	Status            EligibilityStatus
}

// PointChannelEligibility records whether a trusted BNPL purchase channel may
// be used at this exact acceptance point.
type PointChannelEligibility struct {
	MerchantProfileID MerchantProfileID
	AcceptancePointID MerchantAcceptancePointID
	Channel           PurchaseChannel
	Status            EligibilityStatus
}

// PointFinancialTerms is the evaluation of the exact point-scoped policies
// whose immutable refs will be retained by the future origination writer.
type PointFinancialTerms struct {
	AcceptancePointID  MerchantAcceptancePointID
	Currency           Currency
	CommissionBPS      RateBPS
	CommissionPolicy   AgreementPolicyRef
	SettlementPolicy   AgreementPolicyRef
	SettlementSchedule []AgreementSettlementTerm
}

// PointCommercialCheck gathers accepted facts and effective policies without
// relying on untrusted request parameters or merchant-wide defaults.
type PointCommercialCheck struct {
	Point        MerchantAcceptancePoint
	Master       Agreement
	Plan         FinancingPlanVersion
	PlanGrant    PointPlanEligibility
	ChannelGrant PointChannelEligibility
	Current      PointFinancialTerms
	At           time.Time
}

// RequirePointCommercialTerms verifies the accepted plan, channel, commission
// bounds and relative settlement schedule of this point. It is only a commercial
// check: callers still need current source evidence, local activation and locks.
func (a Agreement) RequirePointCommercialTerms(check PointCommercialCheck) (MerchantAgreementCommercialRow, error) {
	const op = "model.Agreement.RequirePointCommercialTerms"

	err := a.ValidateAnnexAuthorityAt(check.Point, check.Master, check.At)
	if err != nil {
		return MerchantAgreementCommercialRow{}, fmt.Errorf("%s: %w: %w", op, ErrPointTermsNotCovered, err)
	}

	p, plan, channel, current := check.Point, check.PlanGrant, check.ChannelGrant, check.Current
	if a.GoverningSince == nil || !a.IsEffectiveAt(check.At) ||
		plan.MerchantProfileID != p.MerchantProfileID || plan.AcceptancePointID != p.ID ||
		channel.MerchantProfileID != p.MerchantProfileID || channel.AcceptancePointID != p.ID ||
		current.AcceptancePointID != p.ID || !plan.Status.IsApproved() || !channel.Status.IsApproved() ||
		!check.Plan.IsPublished() || plan.PlanVersionID.IsZero() || plan.PlanVersionID != check.Plan.ID {
		return MerchantAgreementCommercialRow{}, ErrPointTermsNotCovered
	}

	if channel.Channel != PaymentLinkPurchaseChannel ||
		current.CommissionPolicy.ID == "" || current.CommissionPolicy.Version == "" ||
		current.SettlementPolicy.ID == "" || current.SettlementPolicy.Version == "" {
		return MerchantAgreementCommercialRow{}, ErrPointTermsNotCovered
	}

	var accepted MerchantAgreementTerms
	err = json.Unmarshal(a.TermsSnapshot, &accepted)
	if err != nil {
		return MerchantAgreementCommercialRow{}, fmt.Errorf("%s: decode annex terms: %w", op, err)
	}

	err = accepted.Validate()
	if err != nil {
		return MerchantAgreementCommercialRow{}, fmt.Errorf("%s: validate annex terms: %w", op, err)
	}

	if accepted.Currency != current.Currency {
		return MerchantAgreementCommercialRow{}, ErrPointTermsNotCovered
	}

	schedule, err := check.Plan.Schedule()
	if err != nil {
		return MerchantAgreementCommercialRow{}, fmt.Errorf("%s: evaluate current plan schedule: %w", op, err)
	}

	for _, row := range accepted.Rows {
		if row.Channel == channel.Channel &&
			row.PlanID == check.Plan.PlanID && row.PlanVersionID == check.Plan.ID &&
			row.PlanVersion == check.Plan.Version && row.InstallmentCount == check.Plan.InstallmentCount &&
			row.InitialPaymentRequired == check.Plan.InitialPaymentRequired &&
			reflect.DeepEqual(row.Schedule, schedule) &&
			row.AllowsFinancialTerms(current.CommissionBPS, current.SettlementSchedule) {
			return row, nil
		}
	}

	return MerchantAgreementCommercialRow{}, ErrPointTermsNotCovered
}
