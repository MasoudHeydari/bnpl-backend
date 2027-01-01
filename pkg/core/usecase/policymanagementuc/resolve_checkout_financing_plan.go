package policymanagementuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	configured "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ErrNoEligibleCheckoutFinancingPlan means every ordered financing_plan_codes
// candidate was skipped for a business ineligibility reason (missing plan,
// inactive, kind mismatch, merchant/channel gate, amount, or agreement).
// Callers may treat it like dynamicpolicy.ErrNotConfigured for "kind
// unavailable" UX. It is distinct from technical failures, which never fall
// through to the next code.
var ErrNoEligibleCheckoutFinancingPlan = errors.New("no eligible checkout financing plan")

// CheckoutFinancingPlanRepos binds the repositories needed to evaluate one
// ordered financing_plan_codes list inside the caller's transaction.
type CheckoutFinancingPlanRepos struct {
	Plans             repo.FinancingPlanQueryer
	MerchantFinancing repo.MerchantFinancingEligibilityQueryer
	PurchaseChannels  repo.MerchantPurchaseChannelEligibilityQueryer
	Agreements        repo.AgreementQueryer
}

// CheckoutFinancingPlanQuery carries the already-decoded checkout policy
// configuration and the purchase facts used to pick the first eligible plan.
type CheckoutFinancingPlanQuery struct {
	// Configuration is the matched checkout policy document (schema v2).
	Configuration configured.Configuration

	// MerchantProfileID is the merchant offering the purchase.
	MerchantProfileID model.MerchantProfileID

	// Channel is the trusted purchase channel for this checkout.
	Channel model.PurchaseChannel

	// CreditKind is the credit product the customer selected. It must match
	// Configuration.CreditKind (CurrentCheckout already enforces assignment
	// matching); candidates whose plan kind differs are skipped.
	CreditKind model.CreditKind

	// AmountMinor is the gross requested purchase amount. The financing
	// evaluator applies the cap to financed principal under the business rule.
	AmountMinor uint64

	Currency           model.Currency
	governingAgreement *model.Agreement
	verifyTerms        func(model.Agreement, model.FinancingPlanVersion) error

	// At is the evaluation instant for agreement effectiveness.
	At time.Time

	// RequireCooperationAgreement gates origination on an effective
	// merchant_cooperation agreement. Checkout origination sets this true.
	RequireCooperationAgreement bool

	// bind uses the version selected by Runtime. Configuration-only previews
	// leave this nil and do not authorize a purchase.
	bind func(model.FinancingPlanVersion) (checkout.Policy, error)
}

// CheckoutFinancingPlanResolution is the selected plan freeze plus the
// checkout.Terms needed to build schedules / evaluators for a Decision.
type CheckoutFinancingPlanResolution struct {
	Freeze   model.CheckoutFinancingPlanFreeze
	Version  model.FinancingPlanVersion
	Terms    checkout.Terms
	Evidence EvidenceInput

	evaluator checkout.Policy
}

// ResolveCheckoutFinancingPlan walks Configuration.FinancingPlanCodes in order
// and returns the first ACTIVE published plan that passes every business gate.
//
// Fail-closed (do NOT continue to the next code):
//   - nil deps / invalid query arguments
//   - invalid Configuration (should already be DecodeConfiguration-validated)
//   - storage / unexpected errors from GetByCode, version load, eligibility,
//     channel, or agreement lookups
//
// Business ineligibility (MAY continue to the next candidate):
//   - plan code not found
//   - plan not ACTIVE or current version missing / not published
//   - plan credit_kind mismatch
//   - merchant financing eligibility missing or not approved
//
// Channel eligibility and (when required) cooperation agreement are merchant-
// level gates evaluated once before the ordered walk; failure there means no
// candidate can succeed and yields ErrNoEligibleCheckoutFinancingPlan (or a
// wrapped storage error when the lookup itself fails).
func ResolveCheckoutFinancingPlan(
	ctx context.Context,
	deps CheckoutFinancingPlanRepos,
	query CheckoutFinancingPlanQuery,
) (CheckoutFinancingPlanResolution, error) {
	const op = "policymanagementuc.ResolveCheckoutFinancingPlan"

	if deps.Plans == nil ||
		deps.MerchantFinancing == nil ||
		deps.PurchaseChannels == nil ||
		deps.Agreements == nil {
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: financing plan resolution deps are required", op)
	}

	if query.MerchantProfileID.IsZero() {
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: merchant profile id is required", op)
	}

	if !query.Channel.IsValid() {
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: purchase channel is required", op)
	}

	if query.AmountMinor == 0 {
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: requested amount must be positive", op)
	}

	if !query.CreditKind.IsValid() {
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: credit kind is required", op)
	}

	if len(query.Configuration.FinancingPlanCodes) < 1 {
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: financing_plan_codes is empty", op)
	}

	if model.EffectiveCreditKind(query.Configuration.CreditKind) != model.EffectiveCreditKind(query.CreditKind) {
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: configuration credit kind does not match query", op)
	}

	at := query.At
	if at.IsZero() {
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: evaluation time is required", op)
	}

	channelEligible, err := merchantChannelApproved(
		ctx,
		deps.PurchaseChannels,
		query.MerchantProfileID,
		query.Channel,
	)
	if err != nil {
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: channel eligibility: %w", op, err)
	}

	if !channelEligible {
		// Business ineligibility of the merchant/channel pair — no plan can be
		// offered. Do not walk codes.
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: %w", op, ErrNoEligibleCheckoutFinancingPlan)
	}

	if query.RequireCooperationAgreement {
		if !query.Currency.IsValid() {
			return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: agreement currency is required", op)
		}

		agreement, agreementErr := deps.Agreements.FindEffectiveForMerchant(
			ctx,
			query.MerchantProfileID,
			model.MerchantCooperationAgreementType,
			at,
		)
		if agreementErr != nil && !cerr.IsCode(agreementErr, cerr.CodeResourceNotFound) {
			return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: cooperation agreement: %w", op, agreementErr)
		}

		if agreementErr != nil || !agreement.IsEffectiveAt(at) {
			return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: %w", op, ErrNoEligibleCheckoutFinancingPlan)
		}

		// A malformed authoritative snapshot is a data fault, not a business denial.
		if _, err := agreement.MerchantTerms(); err != nil {
			return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: invalid signed merchant terms: %w", op, err)
		}

		query.governingAgreement = &agreement
	}

	for _, code := range query.Configuration.FinancingPlanCodes {
		resolution, pickErr := evaluateCheckoutFinancingPlanCandidate(
			ctx,
			deps,
			query,
			code,
		)
		if pickErr != nil {
			if errors.Is(pickErr, errCheckoutFinancingPlanIneligible) {
				// Business ineligibility of this candidate — try the next code.
				continue
			}

			// Technical / invalid-state errors fail closed without falling through.
			return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: code %q: %w", op, code, pickErr)
		}

		return resolution, nil
	}

	return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: %w", op, ErrNoEligibleCheckoutFinancingPlan)
}

// errCheckoutFinancingPlanIneligible is a private signal that the current code
// may be skipped. It must never be returned to callers of
// ResolveCheckoutFinancingPlan.
var errCheckoutFinancingPlanIneligible = errors.New("checkout financing plan candidate ineligible")

func evaluateCheckoutFinancingPlanCandidate(
	ctx context.Context,
	deps CheckoutFinancingPlanRepos,
	query CheckoutFinancingPlanQuery,
	code string,
) (CheckoutFinancingPlanResolution, error) {
	const op = "policymanagementuc.evaluateCheckoutFinancingPlanCandidate"

	plan, err := deps.Plans.GetByCode(ctx, code)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return CheckoutFinancingPlanResolution{}, errCheckoutFinancingPlanIneligible
		}

		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: get plan by code: %w", op, err)
	}

	if plan.Status != model.ActiveFinancingPlanStatus || plan.CurrentVersion < 1 {
		return CheckoutFinancingPlanResolution{}, errCheckoutFinancingPlanIneligible
	}

	if model.EffectiveCreditKind(plan.CreditKind) != model.EffectiveCreditKind(query.CreditKind) {
		return CheckoutFinancingPlanResolution{}, errCheckoutFinancingPlanIneligible
	}

	version, err := deps.Plans.GetVersionByNumber(ctx, plan.ID, plan.CurrentVersion)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return CheckoutFinancingPlanResolution{}, errCheckoutFinancingPlanIneligible
		}

		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: get current plan version: %w", op, err)
	}

	if !version.IsPublished() {
		return CheckoutFinancingPlanResolution{}, errCheckoutFinancingPlanIneligible
	}

	eligibility, err := deps.MerchantFinancing.GetByMerchantAndPlanVersion(
		ctx,
		query.MerchantProfileID,
		plan.ID,
		version.ID,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return CheckoutFinancingPlanResolution{}, errCheckoutFinancingPlanIneligible
		}

		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: merchant financing eligibility: %w", op, err)
	}

	if !eligibility.AllowsVersion(query.MerchantProfileID, plan.ID, version.ID) {
		return CheckoutFinancingPlanResolution{}, errCheckoutFinancingPlanIneligible
	}

	if err := version.ValidateExecutableCheckoutSchedule(plan.CreditKind); err != nil {
		if errors.Is(err, model.ErrFinancingPlanScheduleUnsupported) {
			return CheckoutFinancingPlanResolution{}, errCheckoutFinancingPlanIneligible
		}

		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: invalid persisted financing schedule: %w", op, err)
	}

	if query.governingAgreement != nil {
		if query.verifyTerms != nil {
			if err := query.verifyTerms(*query.governingAgreement, version); err != nil {
				if cerr.IsCode(err, cerr.CodeConflict) {
					return CheckoutFinancingPlanResolution{}, errCheckoutFinancingPlanIneligible
				}

				return CheckoutFinancingPlanResolution{}, cerr.ServiceUnavailable(
					fmt.Errorf("%s: read current commercial terms: %w", op, err),
				)
			}
		} else if _, err := query.governingAgreement.RequireMerchantPlan(query.Channel, query.Currency, version); err != nil {
			return CheckoutFinancingPlanResolution{}, errCheckoutFinancingPlanIneligible
		}
	}

	var terms checkout.Terms
	var evaluator checkout.Policy
	if query.bind != nil {
		evaluator, err = query.bind(version)
		if err == nil {
			terms = evaluator.Terms()
		}
	} else {
		terms, err = configured.TermsFromPlan(query.Configuration, version)
	}

	if err != nil {
		// Invalid combination of config windows and plan terms is a
		// configuration / data defect — fail closed, do not skip.
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: build terms: %w", op, err)
	}

	freeze := model.CheckoutFinancingPlanFreeze{
		CreditKind:             model.EffectiveCreditKind(plan.CreditKind),
		FinancingPlanID:        plan.ID,
		FinancingPlanVersionID: version.ID,
		FinancingPlanCode:      plan.Code,
		InitialPaymentRequired: version.InitialPaymentRequired,
	}
	if err := freeze.Validate(); err != nil {
		return CheckoutFinancingPlanResolution{}, fmt.Errorf("%s: freeze: %w", op, err)
	}

	return CheckoutFinancingPlanResolution{
		Freeze:    freeze,
		Version:   version,
		Terms:     terms,
		evaluator: evaluator,
	}, nil
}

func merchantChannelApproved(
	ctx context.Context,
	channels repo.MerchantPurchaseChannelEligibilityQueryer,
	merchant model.MerchantProfileID,
	channel model.PurchaseChannel,
) (bool, error) {
	const op = "policymanagementuc.merchantChannelApproved"

	row, err := channels.GetByMerchantAndChannel(ctx, merchant, channel)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, nil
		}

		return false, fmt.Errorf("%s: %w", op, err)
	}

	return row.IsApproved(), nil
}

// IsCheckoutFinancingPlanUnavailable reports whether err means no ordered
// candidate was eligible (including the ErrNotConfigured alias path).
func IsCheckoutFinancingPlanUnavailable(err error) bool {
	return errors.Is(err, ErrNoEligibleCheckoutFinancingPlan) ||
		errors.Is(err, dynamicpolicy.ErrNotConfigured)
}

// BindCheckoutPolicy builds a checkout.Policy from an already resolved plan.
func BindCheckoutPolicy(
	ref policy.Ref,
	cfg configured.Configuration,
	version model.FinancingPlanVersion,
) (checkout.Policy, error) {
	const op = "policymanagementuc.BindCheckoutPolicy"

	selected, err := configured.NewFromPlan(ref, cfg, version)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return selected, nil
}
