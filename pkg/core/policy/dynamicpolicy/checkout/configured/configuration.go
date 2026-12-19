package configured

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	v1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	v2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v2"
	v3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

const FamilyCode = "checkout"

// MaxReminderLeadDays bounds discovery even when a historical managed policy
// is not loaded in memory. All managed schedules obey this limit.
const MaxReminderLeadDays uint = 27

// Configuration is the schema-v2 checkout policy document. Installment terms
// come from a resolved FinancingPlanVersion (see TermsFromPlan / NewFromPlan);
// this document only lists candidate plan codes and the shared windows / caps.
type Configuration struct {
	CreditKind                  model.CreditKind `json:"credit_kind"`
	FinancingPlanCodes          []string         `json:"financing_plan_codes"`
	DecisionTTLSeconds          uint             `json:"decision_ttl_seconds"`
	InitialPaymentWindowSeconds uint             `json:"initial_payment_window_seconds"`
	MaxFinancedAmountMinor      uint64           `json:"max_financed_amount_minor"`
	GracePeriodDays             uint             `json:"grace_period_days"`
	ReminderLeadDays            uint             `json:"reminder_lead_days"`
}

// DecodeConfiguration validates a schema-v2 checkout configuration. It does
// not build checkout.Terms: installment count and initial-payment flags live
// on the resolved FinancingPlanVersion.
func DecodeConfiguration(raw json.RawMessage) (Configuration, error) {
	const op = "configured.DecodeConfiguration"

	var c Configuration
	if err := dynamicpolicy.DecodeObject(
		raw,
		&c,
		"credit_kind",
		"financing_plan_codes",
		"decision_ttl_seconds",
		"initial_payment_window_seconds",
		"max_financed_amount_minor",
		"grace_period_days",
		"reminder_lead_days",
	); err != nil {
		return c, fmt.Errorf("%s: %w", op, err)
	}

	if c.DecisionTTLSeconds < 1 ||
		c.DecisionTTLSeconds > 3600 ||
		c.InitialPaymentWindowSeconds > 3600 ||
		c.MaxFinancedAmountMinor == 0 ||
		c.MaxFinancedAmountMinor > math.MaxInt64 ||
		c.ReminderLeadDays < 1 ||
		c.ReminderLeadDays > MaxReminderLeadDays {
		return c, fmt.Errorf("%s: checkout configuration exceeds supported bounds", op)
	}

	switch c.CreditKind {
	case model.PayInInstallmentsCreditKind, model.PayNextMonthCreditKind:
		// credit_kind remains for assignment matching via ImplicitConditions.
	default:
		return c, fmt.Errorf("%s: unsupported credit kind", op)
	}

	if len(c.FinancingPlanCodes) < 1 {
		return c, fmt.Errorf("%s: financing_plan_codes must contain at least one code", op)
	}

	seen := make(map[string]struct{}, len(c.FinancingPlanCodes))
	for i, code := range c.FinancingPlanCodes {
		if err := model.ValidateFinancingPlanCode(code); err != nil {
			return c, fmt.Errorf("%s: financing_plan_codes[%d]: %w", op, i, err)
		}

		if _, ok := seen[code]; ok {
			return c, fmt.Errorf("%s: financing_plan_codes contains duplicate %q", op, code)
		}

		seen[code] = struct{}{}
	}

	return c, nil
}

// TermsFromPlan builds checkout.Terms from a resolved plan version and the
// shared windows/caps on the policy configuration.
//
// Interim mapping: InitialPaymentRequired + InstallmentCount select the
// existing v1/v2/v3 evaluator shape (activation mode, due-date rule, cadence).
// The frozen FinancingPlanCode/version on the decision is already the source of
// truth for plan identity; driving schedules from FinancingSchedule /
// FinancingPlanVersion.Schedule() is the next step.
func TermsFromPlan(cfg Configuration, version model.FinancingPlanVersion) (checkout.Terms, error) {
	return termsFromPlan(cfg, version, checkout.FullFinancingOnly)
}

func termsFromPlan(cfg Configuration, version model.FinancingPlanVersion, mode checkout.FinancingMode) (checkout.Terms, error) {
	const op = "configured.TermsFromPlan"
	if mode != checkout.FullFinancingOnly &&
		(mode != checkout.PartialWithUpfrontFinancing || cfg.CreditKind != model.PayInInstallmentsCreditKind || !version.InitialPaymentRequired) {
		return checkout.Terms{}, fmt.Errorf("%s: financing mode %q is incompatible with the selected plan", op, mode)
	}

	if version.InstallmentCount < 1 {
		return checkout.Terms{}, fmt.Errorf("%s: plan version installment count must be positive", op)
	}

	var t checkout.Terms

	switch cfg.CreditKind {
	case model.PayNextMonthCreditKind:
		if version.InstallmentCount != 1 || version.InitialPaymentRequired {
			return checkout.Terms{}, fmt.Errorf(
				"%s: pay_next_month requires one deferred installment without an initial payment",
				op,
			)
		}

		t = v3.New().Terms()

	case model.PayInInstallmentsCreditKind:
		if version.InitialPaymentRequired {
			t = v1.New().Terms()
		} else {
			t = v2.New().Terms()
		}

	default:
		return checkout.Terms{}, fmt.Errorf("%s: unsupported credit kind", op)
	}

	// Configured checkout only executes the canonical schedule for the plan's
	// kind and payment shape. Origination verifies the published schedule
	// matches it before binding; historical reconstruction uses the freeze.
	schedule, err := model.DefaultFinancingSchedule(cfg.CreditKind, version.InstallmentCount, version.InitialPaymentRequired)
	if err != nil {
		return checkout.Terms{}, fmt.Errorf("%s: resolve repayment tenure: %w", op, err)
	}

	t.CreditKind = cfg.CreditKind
	t.InstallmentCount = version.InstallmentCount
	t.MerchantTenureMonths = max(schedule.RepaymentTenureMonths(), 1)
	t.DecisionTTL = time.Duration(cfg.DecisionTTLSeconds) * time.Second
	t.FirstInstallmentPaymentWindow = time.Duration(cfg.InitialPaymentWindowSeconds) * time.Second
	t.MaxFinancedAmountMinor = cfg.MaxFinancedAmountMinor
	t.FinancingMode = mode
	t.Repayment.GracePeriodDays = cfg.GracePeriodDays
	t.Repayment.Reminder.LeadDays = cfg.ReminderLeadDays

	if version.InitialPaymentRequired {
		t.ActivationMode = checkout.ActivationAfterInitialPayment
		if t.FirstInstallmentPaymentWindow == 0 {
			return checkout.Terms{}, fmt.Errorf(
				"%s: initial payment plans require a positive initial_payment_window_seconds",
				op,
			)
		}
	} else {
		t.ActivationMode = checkout.ActivationAfterMerchantFunding
		t.FirstInstallmentPaymentWindow = 0
	}

	if err := checkout.ValidateTerms(t); err != nil {
		return checkout.Terms{}, fmt.Errorf("%s: %w", op, err)
	}

	return t, nil
}

// NewFromPlan binds a policy reference to terms derived from cfg + the resolved
// FinancingPlanVersion.
func NewFromPlan(
	ref policy.Ref,
	cfg Configuration,
	version model.FinancingPlanVersion,
) (checkout.Policy, error) {
	return newFromPlan(ref, cfg, version, checkout.FullFinancingOnly)
}

func newFromPlan(ref policy.Ref, cfg Configuration, version model.FinancingPlanVersion, mode checkout.FinancingMode) (checkout.Policy, error) {
	const op = "configured.NewFromPlan"

	if ref.ID == "" || ref.Version == "" {
		return nil, fmt.Errorf("%s: policy reference required", op)
	}

	t, err := termsFromPlan(cfg, version, mode)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if cfg.CreditKind == model.PayNextMonthCreditKind {
		return v3.NewConfigured(ref, t), nil
	}

	if version.InitialPaymentRequired {
		return v1.NewConfigured(ref, t), nil
	}

	return v2.NewConfigured(ref, t), nil
}

func Family() dynamicpolicy.Family {
	return dynamicpolicy.Family{
		Factory: dynamicpolicy.ConfiguredFactory[Evaluator](newEvaluator),
		Scopes:  []string{"global", "credit_owner", "credit_group", "merchant_profile"},
		// Provisional until product confirms merchant_profile vs credit_group.
		// Owner remains most specific; group then merchant; global fallback.
		ScopePrecedence:  []string{"credit_owner", "credit_group", "merchant_profile", "global"},
		Code:             FamilyCode,
		SchemaVersion:    2,
		Composition:      dynamicpolicy.CompositionFirstMatch,
		EvaluatorVersion: "v1",
		Schema: json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": [
    "credit_kind",
    "financing_plan_codes",
    "decision_ttl_seconds",
    "initial_payment_window_seconds",
    "max_financed_amount_minor",
    "grace_period_days",
    "reminder_lead_days"
  ],
  "properties": {
    "credit_kind": {
      "enum": [
        "pay_in_installments",
        "pay_next_month"
      ]
    },
    "financing_plan_codes": {
      "type": "array",
      "minItems": 1,
      "items": {
        "type": "string",
        "pattern": "^[a-z][a-z0-9_]{0,63}$"
      }
    },
    "decision_ttl_seconds": {
      "type": "integer",
      "minimum": 1,
      "maximum": 3600
    },
    "initial_payment_window_seconds": {
      "type": "integer",
      "minimum": 0,
      "maximum": 3600
    },
    "max_financed_amount_minor": {
      "type": "integer",
      "minimum": 1,
      "maximum": 9223372036854775807
    },
    "grace_period_days": {
      "type": "integer",
      "minimum": 0,
      "maximum": 31
    },
    "reminder_lead_days": {
      "type": "integer",
      "minimum": 1,
      "maximum": 27
    }
  }
}`),
		Fields: map[string]condition.Kind{
			"credit_kind":            condition.String,
			"currency":               condition.String,
			"requested_amount_minor": condition.Integer,
		},
		ImplicitConditions: func(raw json.RawMessage) (*condition.Expression, error) {
			c, err := DecodeConfiguration(raw)
			if err != nil {
				return nil, err
			}

			kind, err := json.Marshal(c.CreditKind)
			if err != nil {
				return nil, err
			}

			return &condition.Expression{Field: "credit_kind", Operator: "eq", Value: kind}, nil
		},
		Validate: func(raw json.RawMessage) error {
			_, err := DecodeConfiguration(raw)

			return err
		},
	}
}

func Facts(kind model.CreditKind, currency model.Currency, amount uint64) map[string]condition.Value {
	if amount > math.MaxInt64 {
		amount = math.MaxInt64
	}

	return map[string]condition.Value{
		"credit_kind":            condition.StringValue(string(model.EffectiveCreditKind(kind))),
		"currency":               condition.StringValue(string(currency)),
		"requested_amount_minor": condition.IntegerValue(int64(amount)),
	}
}

// Evaluator holds the versioned checkout rules for a policy document. A
// financing plan selected under the existing eligibility checks is supplied
// separately; raw policy documents cannot reconstruct historical obligations.
type Evaluator interface {
	Configuration() Configuration
	Bind(model.FinancingPlanVersion, checkout.FinancingMode) (checkout.Policy, error)
}

type checkoutEvaluator struct {
	ref    policy.Ref
	config Configuration
}

func newEvaluator(ref policy.Ref, raw json.RawMessage) (Evaluator, error) {
	cfg, err := DecodeConfiguration(raw)
	if err != nil {
		return nil, err
	}

	return checkoutEvaluator{ref: ref, config: cfg}, nil
}

func (e checkoutEvaluator) Configuration() Configuration {
	cfg := e.config
	cfg.FinancingPlanCodes = append([]string(nil), cfg.FinancingPlanCodes...)
	return cfg
}

func (e checkoutEvaluator) Bind(plan model.FinancingPlanVersion, mode checkout.FinancingMode) (checkout.Policy, error) {
	return newFromPlan(e.ref, e.config, plan, mode)
}
