package policymanagementuc

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning"
	merchantprovisioningv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
)

// Simulation modes. A family without a dedicated evaluator reports only
// whether the hypothetical conditions match.
const (
	SimulationModeConfigurationMatch   = "configuration_match"
	SimulationModeMerchantEvaluation   = "merchant_evaluation"
	SimulationModeCheckout             = "checkout_evaluation"
	SimulationModeInitialCredit        = "initial_credit_limit_evaluation"
	SimulationModeCollections          = "collections_evaluation"
	SimulationModeRepaymentReminder    = "repayment_reminder_evaluation"
	SimulationModeMerchantCommission   = "merchant_commission_evaluation"
	SimulationModeCustomerFinancingFee = "customer_financing_fee_evaluation"
	SimulationModeMerchantSettlement   = "merchant_settlement_evaluation"
	simulationReference                = "simulation"
	simulationReasonMatched            = "hypothetical conditions matched the supplied facts"
	simulationReasonNotMatched         = "hypothetical conditions did not match the supplied facts"
	simulationReasonDeclarationInvalid = "declaration violates the hypothetical configuration"
)

// SimulationInput contains hypothetical facts only; it is never used to
// authorize a real merchant or to write a business decision.
type SimulationInput struct {
	Facts         map[string]json.RawMessage `json:"facts,omitempty"`
	Configuration json.RawMessage            `json:"configuration"`
	Conditions    json.RawMessage            `json:"conditions"`
	Declaration   SimulationDeclaration      `json:"declaration"`
}

// SimulationDeclaration is a hypothetical merchant declaration.
type SimulationDeclaration struct {
	MaxAmountMinor  uint64         `json:"max_amount_minor"`
	MaxTenureMonths uint           `json:"max_tenure_months"`
	Currency        model.Currency `json:"currency"`
}

// SimulationCandidate describes one hypothetical policy the evaluator
// considered. A single-configuration simulation examines exactly one.
type SimulationCandidate struct {
	Reference string `json:"reference"`
	Matched   bool   `json:"matched"`
	Reason    string `json:"reason"`
}

// SimulationResult is the family-neutral outcome of a dry run. Output carries
// the evaluator result as JSON; Terms is kept for merchant provisioning
// backward compatibility. Approved is set only when the evaluator produces an
// approval-like outcome (merchant provisioning and initial credit limit).
type SimulationResult struct {
	Family         string                             `json:"family"`
	Configuration  json.RawMessage                    `json:"configuration,omitempty"`
	Mode           string                             `json:"mode"`
	Matched        bool                               `json:"matched"`
	Approved       bool                               `json:"approved"`
	Issues         []model.MerchantParticipationIssue `json:"issues,omitempty"`
	Terms          *merchantprovisioning.Terms        `json:"terms,omitempty"`
	Output         json.RawMessage                    `json:"output,omitempty"`
	Examined       []SimulationCandidate              `json:"examined,omitempty"`
	SelectedReason string                             `json:"selected_reason,omitempty"`
}

type checkoutSimulationOutput struct {
	CreditKind                    model.CreditKind `json:"credit_kind"`
	FinancingPlanCodes            []string         `json:"financing_plan_codes"`
	DecisionTTLSeconds            int64            `json:"decision_ttl_seconds"`
	FirstInstallmentWindowSeconds int64            `json:"first_installment_payment_window_seconds"`
	MaxFinancedAmountMinor        uint64           `json:"max_financed_amount_minor"`
	GracePeriodDays               uint             `json:"grace_period_days"`
	ReminderLeadDays              uint             `json:"reminder_lead_days"`
}

type initialCreditSimulationOutput struct {
	DefaultAmountMinor uint64         `json:"default_amount_minor"`
	MaxAmountMinor     uint64         `json:"max_amount_minor"`
	Currency           model.Currency `json:"currency"`
	ValidForSeconds    int64          `json:"valid_for_seconds"`
	ApprovalReasonCode string         `json:"approval_reason_code"`
}

type collectionsSimulationOutput struct {
	DefaultAfterDays     uint   `json:"default_after_days"`
	LateFeeRateNumerator uint64 `json:"late_fee_rate_numerator"`
	BusinessLocation     string `json:"business_location"`
}

type reminderSimulationOutput struct {
	PreDueHour   int `json:"pre_due_hour"`
	DueTodayHour int `json:"due_today_hour"`
	GraceHour    int `json:"grace_hour"`
}

// Simulate executes the same evaluators as the live path for every dynamic
// family. It does not query or mutate a merchant, an assignment, a decision, or
// any external system.
func (uc *UseCase) Simulate(family string, in SimulationInput) (SimulationResult, error) {
	const op = "policymanagementuc.UseCase.Simulate"

	expr, err := uc.Validate(family, in.Configuration, in.Conditions)
	if err != nil {
		return SimulationResult{}, err
	}

	f, ok := uc.registry.Family(family)
	if !ok {
		return SimulationResult{}, cerr.InvalidArgument(fmt.Errorf("%s: unknown policy family", op))
	}

	predicate, err := dynamicpolicy.CompileConditions(f, in.Configuration, expr)
	if err != nil {
		return SimulationResult{}, cerr.InvalidArgument(err)
	}

	if family == merchantprovisioningv1.FamilyCode {
		return uc.simulateMerchant(f, in, predicate)
	}

	facts, err := decodeSimulationFacts(f, in.Facts)
	if err != nil {
		return SimulationResult{}, err
	}

	matched, err := predicate.Match(facts)
	if err != nil {
		return SimulationResult{}, cerr.InvalidArgument(err)
	}

	result := SimulationResult{
		Family:  family,
		Mode:    simulationMode(family),
		Matched: matched,
	}

	if !matched {
		result.Examined = []SimulationCandidate{{Reference: simulationReference, Reason: simulationReasonNotMatched}}
		result.SelectedReason = simulationReasonNotMatched

		return result, nil
	}

	result.Configuration = append(json.RawMessage(nil), in.Configuration...)
	result.Examined = []SimulationCandidate{{Reference: simulationReference, Matched: true, Reason: simulationReasonMatched}}
	result.SelectedReason = simulationReasonMatched

	output, approved, err := uc.evaluateSimulation(family, in.Configuration, in.Facts)
	if err != nil {
		return SimulationResult{}, fmt.Errorf("%s: evaluate %s: %w", op, family, err)
	}

	result.Output = output
	result.Approved = approved

	return result, nil
}

func simulationMode(family string) string {
	switch family {
	case configuredcheckout.FamilyCode:
		return SimulationModeCheckout

	case initialcreditlimit.FamilyCode:
		return SimulationModeInitialCredit

	case collectionsv3.FamilyCode:
		return SimulationModeCollections

	case reminderv1.FamilyCode:
		return SimulationModeRepaymentReminder

	case merchantcommission.FamilyCode:
		return SimulationModeMerchantCommission

	case customerfinancingfee.FamilyCode:
		return SimulationModeCustomerFinancingFee

	case merchantsettlement.FamilyCode:
		return SimulationModeMerchantSettlement

	default:
		return SimulationModeConfigurationMatch
	}
}

func decodeSimulationFacts(f dynamicpolicy.Family, raw map[string]json.RawMessage) (map[string]condition.Value, error) {
	const op = "policymanagementuc.decodeSimulationFacts"

	facts := make(map[string]condition.Value, len(raw))

	for name, value := range raw {
		// Activation is the evaluator's date anchor, never an assignment
		// fact: origination must select the policy before activation occurs.
		if f.Code == merchantsettlement.FamilyCode && name == "activation_at" {
			continue
		}

		kind, ok := f.Fields[name]
		if !ok {
			return nil, cerr.InvalidArgument(fmt.Errorf("%s: unknown simulation fact %s", op, name))
		}

		decoded, err := condition.DecodeFact(kind, value)
		if err != nil {
			return nil, cerr.InvalidArgument(err)
		}

		facts[name] = decoded
	}

	return facts, nil
}

// evaluateSimulation builds the current generation for an unpublished document.
func (uc *UseCase) evaluateSimulation(family string, configuration json.RawMessage, facts map[string]json.RawMessage) (json.RawMessage, bool, error) {
	f, ok := uc.registry.Family(family)
	if !ok {
		return nil, false, cerr.InvalidArgument(fmt.Errorf("unknown policy family %s", family))
	}

	return uc.evaluateCandidateSimulation(simulationCandidate(f, configuration), facts)
}

func simulationCandidate(f dynamicpolicy.Family, raw json.RawMessage) dynamicpolicy.Candidate {
	return dynamicpolicy.Candidate{
		Family: f.Code, PolicyID: simulationReference, Version: "v1",
		SchemaVersion: f.SchemaVersion, EvaluatorVersion: f.EvaluatorVersion, Configuration: raw,
	}
}

// evaluateCandidateSimulation uses precisely the generation of a matched
// durable or hypothetical assignment. The family contract determines which
// pure computation is meaningful without creating real business records.
func (uc *UseCase) evaluateCandidateSimulation(candidate dynamicpolicy.Candidate, facts map[string]json.RawMessage) (json.RawMessage, bool, error) {
	const op = "policymanagementuc.UseCase.evaluateCandidateSimulation"

	switch candidate.Family {
	case configuredcheckout.FamilyCode:
		evaluator, err := dynamicpolicy.BuildCandidate[configuredcheckout.Evaluator](uc.registry, candidate, nil)
		if err != nil {
			return nil, false, cerr.ServiceUnavailable(err)
		}

		cfg := evaluator.Configuration()
		// Simulation does not resolve FinancingPlan rows. It reports the
		// ordered candidate codes and shared windows/caps from the document.
		raw, err := json.Marshal(checkoutSimulationOutput{
			CreditKind:                    model.EffectiveCreditKind(cfg.CreditKind),
			FinancingPlanCodes:            append([]string(nil), cfg.FinancingPlanCodes...),
			DecisionTTLSeconds:            int64(cfg.DecisionTTLSeconds),
			FirstInstallmentWindowSeconds: int64(cfg.InitialPaymentWindowSeconds),
			MaxFinancedAmountMinor:        cfg.MaxFinancedAmountMinor,
			GracePeriodDays:               cfg.GracePeriodDays,
			ReminderLeadDays:              cfg.ReminderLeadDays,
		})
		if err != nil {
			return nil, false, fmt.Errorf("%s: marshal checkout output: %w", op, err)
		}

		return raw, false, nil

	case initialcreditlimit.FamilyCode:
		selected, err := dynamicpolicy.BuildCandidate[initialcreditlimit.Policy](uc.registry, candidate, nil)
		if err != nil {
			return nil, false, cerr.ServiceUnavailable(err)
		}

		terms := selected.Terms()
		raw, err := json.Marshal(initialCreditSimulationOutput{
			DefaultAmountMinor: terms.DefaultAmountMinor,
			MaxAmountMinor:     terms.MaxAmountMinor,
			Currency:           terms.Currency,
			ValidForSeconds:    int64(terms.ValidFor / time.Second),
			ApprovalReasonCode: terms.ApprovalReasonCode,
		})
		if err != nil {
			return nil, false, fmt.Errorf("%s: marshal initial credit output: %w", op, err)
		}

		return raw, true, nil

	case collectionsv3.FamilyCode:
		location := uc.clock.BusinessLocation()

		selected, err := dynamicpolicy.BuildCandidate[collections.ManagedPolicy](uc.registry, candidate, location)
		if err != nil {
			return nil, false, cerr.ServiceUnavailable(err)
		}

		numerator, _ := selected.LateFeeRate()
		raw, err := json.Marshal(collectionsSimulationOutput{
			DefaultAfterDays:     selected.DefaultAfterDays(),
			LateFeeRateNumerator: numerator,
			BusinessLocation:     location.String(),
		})
		if err != nil {
			return nil, false, fmt.Errorf("%s: marshal collections output: %w", op, err)
		}

		return raw, false, nil

	case reminderv1.FamilyCode:
		selected, err := dynamicpolicy.BuildCandidate[reminderv1.Evaluator](uc.registry, candidate, nil)
		if err != nil {
			return nil, false, cerr.ServiceUnavailable(err)
		}

		hours := selected.Configuration()
		raw, err := json.Marshal(reminderSimulationOutput{
			PreDueHour:   hours.PreDueHour,
			DueTodayHour: hours.DueTodayHour,
			GraceHour:    hours.GraceHour,
		})
		if err != nil {
			return nil, false, fmt.Errorf("%s: marshal reminder output: %w", op, err)
		}

		return raw, false, nil

	case merchantcommission.FamilyCode:
		selected, err := dynamicpolicy.BuildCandidate[merchantcommission.Evaluator](uc.registry, candidate, nil)
		if err != nil {
			return nil, false, cerr.ServiceUnavailable(err)
		}

		channel, err := simulationStringFact(facts, "purchase_channel")
		if err != nil {
			return nil, false, err
		}

		evaluation, err := selected.Evaluate(model.PurchaseChannel(channel))
		if err != nil {
			return nil, false, cerr.ServiceUnavailable(err)
		}

		raw, err := json.Marshal(evaluation)
		if err != nil {
			return nil, false, fmt.Errorf("%s: marshal merchant commission output: %w", op, err)
		}

		return raw, false, nil

	case customerfinancingfee.FamilyCode:
		selected, err := dynamicpolicy.BuildCandidate[customerfinancingfee.Evaluator](uc.registry, candidate, nil)
		if err != nil {
			return nil, false, cerr.ServiceUnavailable(err)
		}

		order, err := simulationIntFact(facts, "installment_order")
		if err != nil {
			return nil, false, err
		}

		evaluation, err := selected.Evaluate(order)
		if err != nil {
			return nil, false, cerr.ServiceUnavailable(err)
		}

		raw, err := json.Marshal(evaluation)
		if err != nil {
			return nil, false, fmt.Errorf("%s: marshal customer financing fee output: %w", op, err)
		}

		return raw, false, nil

	case merchantsettlement.FamilyCode:
		selected, err := dynamicpolicy.BuildCandidate[merchantsettlement.Evaluator](uc.registry, candidate, nil)
		if err != nil {
			return nil, false, cerr.ServiceUnavailable(err)
		}

		activationRaw, err := simulationStringFact(facts, "activation_at")
		if err != nil {
			return nil, false, err
		}

		activationAt, err := time.Parse(time.RFC3339, activationRaw)
		if err != nil {
			return nil, false, cerr.InvalidArgument(fmt.Errorf("%s: activation_at must be RFC3339: %w", op, err))
		}

		evaluation, err := selected.Evaluate(activationAt)
		if err != nil {
			return nil, false, cerr.ServiceUnavailable(err)
		}

		raw, err := json.Marshal(evaluation)
		if err != nil {
			return nil, false, fmt.Errorf("%s: marshal merchant settlement output: %w", op, err)
		}

		return raw, false, nil

	case merchantprovisioningv1.FamilyCode:
		evaluator, err := dynamicpolicy.BuildCandidate[merchantprovisioning.Policy](uc.registry, candidate, nil)
		if err != nil {
			return nil, false, cerr.ServiceUnavailable(err)
		}

		amount, err := simulationUintFact[uint64](facts, "declaration.max_amount_minor")
		if err != nil {
			return nil, false, err
		}

		tenure, err := simulationUintFact[uint](facts, "declaration.max_tenure_months")
		if err != nil {
			return nil, false, err
		}

		currency, err := simulationStringFact(facts, "declaration.currency")
		if err != nil {
			return nil, false, err
		}

		terms, err := evaluator.Evaluate(model.MerchantSelfDeclaration{
			MaxAmountMinor: amount, MaxTenureMonths: tenure, Currency: model.Currency(currency),
		})
		if err != nil {
			var declarationErr *merchantprovisioning.DeclarationError
			if errors.As(err, &declarationErr) {
				raw, encodingErr := json.Marshal(struct {
					Approved bool                               `json:"approved"`
					Issues   []model.MerchantParticipationIssue `json:"issues"`
				}{false, declarationErr.Issues})
				return raw, false, encodingErr
			}

			return nil, false, fmt.Errorf("%s: evaluate merchant declaration: %w", op, err)
		}

		raw, err := json.Marshal(terms)
		return raw, err == nil, err

	default:
		return nil, false, nil
	}
}

func simulationStringFact(facts map[string]json.RawMessage, name string) (string, error) {
	const op = "policymanagementuc.simulationStringFact"

	raw, ok := facts[name]
	if !ok {
		return "", cerr.InvalidArgument(fmt.Errorf("%s: missing simulation fact %s", op, name))
	}

	var value string
	if err := json.Unmarshal(raw, &value); err != nil || value == "" {
		return "", cerr.InvalidArgument(fmt.Errorf("%s: invalid simulation fact %s", op, name))
	}

	return value, nil
}

func simulationIntFact(facts map[string]json.RawMessage, name string) (int, error) {
	const op = "policymanagementuc.simulationIntFact"

	raw, ok := facts[name]
	if !ok {
		return 0, cerr.InvalidArgument(fmt.Errorf("%s: missing simulation fact %s", op, name))
	}

	var value int64
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, cerr.InvalidArgument(fmt.Errorf("%s: invalid simulation fact %s", op, name))
	}

	return int(value), nil
}

func simulationUintFact[T ~uint | ~uint64](facts map[string]json.RawMessage, name string) (T, error) {
	var v T
	raw, ok := facts[name]
	if !ok || string(raw) == "null" || json.Unmarshal(raw, &v) != nil {
		return 0, cerr.InvalidArgument(fmt.Errorf("invalid simulation fact %s", name))
	}

	return v, nil
}

// simulateMerchant keeps the live merchant provisioning Evaluate path and
// reports declaration issues instead of failing the request.
func (uc *UseCase) simulateMerchant(f dynamicpolicy.Family, in SimulationInput, predicate condition.Predicate) (SimulationResult, error) {
	const op = "policymanagementuc.UseCase.simulateMerchant"

	declaration := model.MerchantSelfDeclaration{
		MaxAmountMinor:  in.Declaration.MaxAmountMinor,
		MaxTenureMonths: in.Declaration.MaxTenureMonths,
		Currency:        in.Declaration.Currency,
	}

	result := SimulationResult{
		Family: merchantprovisioningv1.FamilyCode,
		Mode:   SimulationModeMerchantEvaluation,
	}

	matched, err := predicate.Match(merchantprovisioningv1.Facts(declaration))
	if err != nil {
		return SimulationResult{}, cerr.InvalidArgument(err)
	}

	if !matched {
		result.Examined = []SimulationCandidate{{Reference: simulationReference, Reason: simulationReasonNotMatched}}
		result.SelectedReason = simulationReasonNotMatched

		return result, nil
	}

	result.Matched = true
	result.Configuration = append(json.RawMessage(nil), in.Configuration...)
	result.Examined = []SimulationCandidate{{Reference: simulationReference, Matched: true, Reason: simulationReasonMatched}}

	evaluator, err := dynamicpolicy.BuildCandidate[merchantprovisioning.Policy](uc.registry, simulationCandidate(f, in.Configuration), nil)
	if err != nil {
		return SimulationResult{}, cerr.InvalidArgument(err)
	}

	terms, err := evaluator.Evaluate(declaration)
	if err != nil {
		var declarationErr *merchantprovisioning.DeclarationError
		if errors.As(err, &declarationErr) {
			result.Issues = declarationErr.Issues
			result.SelectedReason = simulationReasonDeclarationInvalid

			return result, nil
		}

		return SimulationResult{}, fmt.Errorf("%s: evaluate declaration: %w", op, err)
	}

	raw, err := json.Marshal(terms)
	if err != nil {
		return SimulationResult{}, fmt.Errorf("%s: marshal terms: %w", op, err)
	}

	result.Approved = true
	result.Terms = &terms
	result.Output = raw
	result.SelectedReason = simulationReasonMatched

	return result, nil
}
