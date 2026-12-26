package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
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
	AcceptancePointID     MerchantAcceptancePointID
	Currency              Currency
	CommissionBPS         RateBPS
	CommissionUsedDefault bool
	CommissionPolicy      AgreementPolicyRef
	SettlementPolicy      AgreementPolicyRef
	SettlementSchedule    []AgreementSettlementTerm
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

	if a.GoverningSince == nil || !a.IsEffectiveAt(check.At) || !check.hasExactPointTerms() {
		return MerchantAgreementCommercialRow{}, ErrPointTermsNotCovered
	}

	channel, current := check.ChannelGrant, check.Current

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

// FreezePointAnnexTerms builds non-governing draft terms from the exact
// approved plan and point-scoped policy observations. The point owner and
// effective Master are verified before freezing; this does not issue a PDF,
// create consent, or authorize checkout or settlement.
func (a Agreement) FreezePointAnnexTerms(
	check PointCommercialCheck, plan FinancingPlan,
) (MerchantAgreementTerms, error) {
	const op = "model.Agreement.FreezePointAnnexTerms"

	if a.Status != DraftAgreementStatus || a.DocumentStorageKey != "" || a.DocumentSHA256 != "" ||
		a.GoverningSince != nil || a.SupersededAt != nil || !check.hasExactPointTerms() ||
		check.Point.Status != PendingReadinessAcceptancePointStatus ||
		plan.ID != check.Plan.PlanID || plan.CurrentVersion != check.Plan.Version ||
		plan.Status != ActiveFinancingPlanStatus {
		return MerchantAgreementTerms{}, ErrPointTermsNotCovered
	}

	if err := a.ValidateAnnexAuthorityAt(check.Point, check.Master, check.At); err != nil {
		return MerchantAgreementTerms{}, fmt.Errorf("%s: %w: %w", op, ErrPointTermsNotCovered, err)
	}

	schedule, err := check.Plan.Schedule()
	if err != nil {
		return MerchantAgreementTerms{}, fmt.Errorf("%s: load published plan schedule: %w", op, err)
	}

	current := check.Current
	terms := MerchantAgreementTerms{
		Schema: AgreementSnapshotVersion, Currency: current.Currency,
		Rows: []MerchantAgreementCommercialRow{{
			PlanID: plan.ID, PlanVersionID: check.Plan.ID, PlanVersion: check.Plan.Version, PlanCode: plan.Code,
			InstallmentCount: check.Plan.InstallmentCount, InitialPaymentRequired: check.Plan.InitialPaymentRequired,
			Schedule: schedule, Channel: PaymentLinkPurchaseChannel,
			CommissionAtIssueBPS: current.CommissionBPS,
			CommissionMinBPS:     current.CommissionBPS, CommissionMaxBPS: current.CommissionBPS,
			CommissionPolicy: current.CommissionPolicy, SettlementPolicy: current.SettlementPolicy,
			SettlementSchedule: slices.Clone(current.SettlementSchedule),
		}},
	}
	if err := terms.Validate(); err != nil {
		return MerchantAgreementTerms{}, fmt.Errorf("%s: validate exact point terms: %w", op, err)
	}

	return terms, nil
}

func (check PointCommercialCheck) hasExactPointTerms() bool {
	p, plan, channel, current := check.Point, check.PlanGrant, check.ChannelGrant, check.Current
	return !p.ID.IsZero() && !p.MerchantProfileID.IsZero() &&
		plan.MerchantProfileID == p.MerchantProfileID && plan.AcceptancePointID == p.ID &&
		channel.MerchantProfileID == p.MerchantProfileID && channel.AcceptancePointID == p.ID &&
		current.AcceptancePointID == p.ID && plan.Status.IsApproved() && channel.Status.IsApproved() &&
		check.Plan.IsPublished() && !plan.PlanVersionID.IsZero() && plan.PlanVersionID == check.Plan.ID &&
		channel.Channel == PaymentLinkPurchaseChannel &&
		current.CommissionPolicy.ID != "" && current.CommissionPolicy.Version != "" &&
		current.SettlementPolicy.ID != "" && current.SettlementPolicy.Version != ""
}
