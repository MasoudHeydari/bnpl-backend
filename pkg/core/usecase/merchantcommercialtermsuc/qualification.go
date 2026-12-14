package merchantcommercialtermsuc

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type qualification struct {
	AgreementTemplateID      model.AgreementTemplateID `json:"agreement_template_id"`
	AgreementTemplateVersion int                       `json:"agreement_template_version"`
	DocumentSHA256           string                    `json:"document_sha256"`
	FinancingPlanID          model.FinancingPlanID     `json:"financing_plan_id"`
	CheckoutPolicyID         string                    `json:"checkout_policy_id"`
	CheckoutPolicyVersion    string                    `json:"checkout_policy_version"`
	CommissionPolicyID       string                    `json:"commission_policy_id"`
	CommissionPolicyVersion  string                    `json:"commission_policy_version"`
	SettlementPolicyID       string                    `json:"settlement_policy_id"`
	SettlementPolicyVersion  string                    `json:"settlement_policy_version"`
}

type officialMerchantFloorLocker interface {
	LockOfficialMerchantFloor(context.Context, model.ExternalMerchantID) (*int64, error)
}

func (p proposal) validate() error {
	const op = "merchantcommercialtermsuc.proposal.validate"

	if p.MerchantProfileID.IsZero() || p.AgreementID.IsZero() || p.FinancingPlanVersionID.IsZero() || !p.Channel.IsValid() {
		return cerr.InvalidArgument(fmt.Errorf("%s: merchant profile, governing agreement, exact plan version and channel required", op))
	}

	t := p.Terms
	if t.Currency != model.IRRCurrency || !slices.Equal(t.Currencies, []model.Currency{t.Currency}) ||
		t.MaxAmountMinor == 0 || t.MaxAmountMinor > math.MaxInt64 ||
		t.MaxTenureMonths == 0 || t.MaxTenureMonths > model.MaxMerchantCommercialTenureMonths {
		return cerr.InvalidArgument(fmt.Errorf("%s: exactly one matching supported currency and finite amount and tenure required", op))
	}

	if !slices.Equal(t.FundingModels, []model.FundingModel{model.PlatformFundedFundingModel}) ||
		!slices.Equal(t.SettlementModels, []model.SettlementModel{model.DirectSettlementModel}) {
		return cerr.InvalidArgument(fmt.Errorf("%s: this initial provisioning path supports only explicit platform funding and direct settlement", op))
	}

	switch t.RiskTier {
	case model.LowRiskTier, model.MediumRiskTier, model.HighRiskTier:
		return nil

	default:
		return cerr.InvalidArgument(fmt.Errorf("%s: explicit risk tier required", op))
	}
}

// qualify is called with the profile locked, so suspension, local reference
// reconciliation, eligibility decisions and agreement replacement serialize.
func (uc *UseCase) qualify(
	ctx context.Context,
	tx repo.Tx,
	profile model.MerchantProfile,
	p proposal,
	now time.Time,
) (qualification, error) {
	const op = "merchantcommercialtermsuc.UseCase.qualify"

	if profile.ID != p.MerchantProfileID || !profile.Status.IsActive() ||
		profile.CommercialStatus != model.ActiveMerchantCommercialStatus || profile.Jurisdiction != model.IRJurisdiction ||
		profile.RiskTier != model.HighRiskTier || profile.MaxAmountMinor != 0 || profile.MaxTenureMonths != 0 ||
		profile.Currency != "" || len(profile.Currencies) != 0 || len(profile.FundingModels) != 0 || len(profile.SettlementModels) != 0 {
		return qualification{}, cerr.Conflict(fmt.Errorf("%s: merchant is not an active, unprovisioned profile", op))
	}

	agreement, signed, err := uc.governingTerms(
		ctx,
		tx,
		profile,
		p,
		now,
	)
	if err != nil {
		return qualification{}, err
	}

	planQ := uc.plans.Tx(tx)
	plan, err := planQ.GetByID(ctx, signed.PlanID)
	if err != nil {
		return qualification{}, qualifyReadError(op, "read signed financing plan", err)
	}

	// Checkout takes its policy revision fence before resolving plan versions.
	// Use a merchant/platform scope, never a customer's unrelated grant.
	checkout, ref, err := uc.policies.CurrentCheckout(
		ctx,
		tx,
		plan.CreditKind,
		p.Terms.Currency,
		p.Terms.MaxAmountMinor,
		model.CreditOwnerID{},
		profile.ID,
	)
	if err != nil {
		return qualification{}, fmt.Errorf("%s: resolve effective checkout policy: %w", op, err)
	}

	lockedPlan, err := planQ.LockByID(ctx, signed.PlanID)
	if err != nil {
		return qualification{}, qualifyReadError(op, "lock signed financing plan", err)
	}

	if lockedPlan.Status != model.ActiveFinancingPlanStatus || lockedPlan.CurrentVersion != signed.PlanVersion ||
		lockedPlan.Code != signed.PlanCode || lockedPlan.CreditKind != plan.CreditKind ||
		checkout.CreditKind != lockedPlan.CreditKind || !slices.Contains(checkout.FinancingPlanCodes, lockedPlan.Code) ||
		p.Terms.MaxAmountMinor > checkout.MaxFinancedAmountMinor || ref.ID == "" || ref.Version == "" {
		return qualification{}, cerr.Conflict(fmt.Errorf("%s: signed active plan or requested cap is outside the effective checkout policy", op))
	}

	version, err := planQ.GetVersion(ctx, lockedPlan.ID, p.FinancingPlanVersionID)
	if err != nil {
		return qualification{}, qualifyReadError(op, "read published signed financing plan version", err)
	}

	err = checkSignedPlan(
		agreement,
		p,
		signed,
		lockedPlan,
		version,
	)
	if err != nil {
		return qualification{}, err
	}

	_, err = configured.TermsFromPlan(checkout, version)
	if err != nil {
		return qualification{}, cerr.Conflict(fmt.Errorf("%s: effective checkout policy cannot execute the signed plan: %w", op, err))
	}

	err = uc.requireEligibility(ctx, tx, p, version)
	if err != nil {
		return qualification{}, err
	}

	commission, settlement, err := uc.policies.QualifiedMerchantAgreementPolicies(
		ctx,
		tx,
		agreement,
		p.Channel,
		p.Terms.Currency,
		version,
	)
	if err != nil {
		return qualification{}, fmt.Errorf("%s: verify effective commission and settlement against signed terms: %w", op, err)
	}

	if commission.ID == "" || commission.Version == "" || settlement.ID == "" || settlement.Version == "" {
		return qualification{}, cerr.Conflict(fmt.Errorf("%s: effective financial policy evidence is incomplete", op))
	}

	return qualification{
		AgreementTemplateID:      agreement.TemplateID,
		AgreementTemplateVersion: agreement.TemplateVersion,
		DocumentSHA256:           agreement.DocumentSHA256,
		FinancingPlanID:          lockedPlan.ID,
		CheckoutPolicyID:         ref.ID,
		CheckoutPolicyVersion:    ref.Version,
		CommissionPolicyID:       commission.ID,
		CommissionPolicyVersion:  commission.Version,
		SettlementPolicyID:       settlement.ID,
		SettlementPolicyVersion:  settlement.Version,
	}, nil
}

func (uc *UseCase) governingTerms(
	ctx context.Context,
	tx repo.Tx,
	profile model.MerchantProfile,
	p proposal,
	now time.Time,
) (model.Agreement, model.MerchantAgreementCommercialRow, error) {
	const op = "merchantcommercialtermsuc.UseCase.governingTerms"

	const empty = "the proposal must use an effective accepted governing agreement for this merchant"
	agreementQ := uc.agreement.Tx(tx)
	agreement, err := agreementQ.FindGoverningHead(ctx, model.Agreement{
		MerchantProfileID: &profile.ID, AgreementType: model.MerchantCooperationAgreementType,
	})
	if err != nil {
		return model.Agreement{}, model.MerchantAgreementCommercialRow{}, qualifyReadError(op, empty, err)
	}

	if agreement.ID != p.AgreementID || agreement.MerchantProfileID == nil ||
		*agreement.MerchantProfileID != profile.ID || !agreement.IsEffectiveAt(now) ||
		agreement.GoverningSince == nil || strings.TrimSpace(agreement.DocumentStorageKey) == "" ||
		strings.TrimSpace(agreement.DocumentSHA256) == "" {
		return model.Agreement{}, model.MerchantAgreementCommercialRow{}, cerr.Conflict(fmt.Errorf("%s: %s", op, empty))
	}

	acceptances, err := agreementQ.ListAcceptances(ctx, agreement.ID)
	if err != nil {
		return model.Agreement{}, model.MerchantAgreementCommercialRow{}, fmt.Errorf("%s: read agreement acceptances: %w", op, err)
	}

	if !agreement.HasRequiredAcceptances(acceptances) {
		return model.Agreement{}, model.MerchantAgreementCommercialRow{}, cerr.Conflict(fmt.Errorf("%s: governing agreement lacks distinct document acceptances", op))
	}

	versionsQ := uc.versions.Tx(tx)
	locker, ok := versionsQ.(officialMerchantFloorLocker)
	if !ok {
		return model.Agreement{}, model.MerchantAgreementCommercialRow{}, fmt.Errorf("%s: official merchant floor fence unavailable", op)
	}

	floor, err := locker.LockOfficialMerchantFloor(ctx, profile.ExternalMerchantID)
	if err != nil {
		return model.Agreement{}, model.MerchantAgreementCommercialRow{}, fmt.Errorf("%s: read merchant reference floor: %w", op, err)
	}

	if floor == nil {
		return model.Agreement{}, model.MerchantAgreementCommercialRow{}, cerr.Conflict(fmt.Errorf("%s: official merchant reference is unconfirmed", op))
	}

	err = model.CheckLocalMerchantAgreementAttribution(agreement.PartySnapshot, profile, floor)
	if err != nil {
		return model.Agreement{}, model.MerchantAgreementCommercialRow{}, cerr.Conflict(fmt.Errorf("%s: %w", op, err))
	}

	signed, err := agreement.MerchantTerms()
	if err != nil {
		return model.Agreement{}, model.MerchantAgreementCommercialRow{}, cerr.Conflict(fmt.Errorf("%s: invalid signed commercial terms: %w", op, err))
	}

	if signed.Currency == p.Terms.Currency {
		for _, row := range signed.Rows {
			if row.Channel == p.Channel && row.PlanVersionID == p.FinancingPlanVersionID {
				return agreement, row, nil
			}
		}
	}

	return model.Agreement{}, model.MerchantAgreementCommercialRow{}, cerr.Conflict(
		fmt.Errorf("%s: agreement does not cover the exact requested plan version, currency and channel", op),
	)
}

func checkSignedPlan(
	agreement model.Agreement,
	p proposal,
	signed model.MerchantAgreementCommercialRow,
	plan model.FinancingPlan,
	version model.FinancingPlanVersion,
) error {
	const op = "merchantcommercialtermsuc.checkSignedPlan"

	if version.ID != p.FinancingPlanVersionID || version.ID != signed.PlanVersionID ||
		version.PlanID != plan.ID || signed.PlanID != plan.ID || version.Version != signed.PlanVersion ||
		!version.IsPublished() || !plan.CreditKind.IsEnabled() {
		return cerr.Conflict(fmt.Errorf("%s: an exact published plan for an enabled credit kind is required", op))
	}

	err := version.ValidateExecutableCheckoutSchedule(plan.CreditKind)
	if err != nil {
		return cerr.Conflict(fmt.Errorf("%s: financing schedule is not executable: %w", op, err))
	}

	row, err := agreement.RequireMerchantPlan(p.Channel, p.Terms.Currency, version)
	if err != nil {
		return cerr.Conflict(fmt.Errorf("%s: signed schedule and version differ: %w", op, err))
	}

	if row.PlanVersionID != signed.PlanVersionID {
		return cerr.Conflict(fmt.Errorf("%s: signed schedule does not match the exact proposed version", op))
	}

	if signed.Schedule.RepaymentTenureMonths() > p.Terms.MaxTenureMonths {
		return cerr.Conflict(fmt.Errorf("%s: signed due date exceeds requested tenure", op))
	}

	return nil
}

func (uc *UseCase) requireEligibility(
	ctx context.Context,
	tx repo.Tx,
	p proposal,
	version model.FinancingPlanVersion,
) error {
	const op = "merchantcommercialtermsuc.UseCase.requireEligibility"

	financingQ := uc.financing.Tx(tx)
	financing, err := financingQ.GetByMerchantAndPlanVersion(ctx, p.MerchantProfileID, version.PlanID, version.ID)
	if err != nil {
		return qualifyReadError(op, "current approved financing eligibility required", err)
	}

	if !financing.AllowsVersion(p.MerchantProfileID, version.PlanID, version.ID) {
		return cerr.Conflict(fmt.Errorf("%s: current approved financing eligibility required", op))
	}

	channelsQ := uc.channels.Tx(tx)
	channel, err := channelsQ.GetByMerchantAndChannel(ctx, p.MerchantProfileID, p.Channel)
	if err != nil {
		return qualifyReadError(op, "current approved purchase channel required", err)
	}

	if channel.MerchantProfileID != p.MerchantProfileID || channel.Channel != p.Channel || !channel.IsApproved() {
		return cerr.Conflict(fmt.Errorf("%s: current approved purchase channel required", op))
	}

	return nil
}

func qualifyReadError(op, reason string, err error) error {
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return cerr.Conflict(fmt.Errorf("%s: %s: %w", op, reason, err))
	}

	return fmt.Errorf("%s: %s: %w", op, reason, err)
}
