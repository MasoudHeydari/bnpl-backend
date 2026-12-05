// Package configured binds validated business terms to the reviewed checkout
// evaluators. It does not introduce new financial algorithms or products.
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

type Configuration struct {
	CreditKind                  model.CreditKind `json:"credit_kind"`
	InstallmentCount            int              `json:"installment_count"`
	InitialPaymentRequired      bool             `json:"initial_payment_required"`
	DecisionTTLSeconds          uint             `json:"decision_ttl_seconds"`
	InitialPaymentWindowSeconds uint             `json:"initial_payment_window_seconds"`
	MaxFinancedAmountMinor      uint64           `json:"max_financed_amount_minor"`
	GracePeriodDays             uint             `json:"grace_period_days"`
	ReminderLeadDays            uint             `json:"reminder_lead_days"`
}

// DecodeConfiguration keeps the launch full-financing-only rule and current
// product identity constraints. New kinds, plans and partial financing are
// deliberately not enabled by changing a JSON field in phase 1.
func DecodeConfiguration(raw json.RawMessage) (Configuration, checkout.Terms, error) {
	var c Configuration
	var t checkout.Terms
	if err := dynamicpolicy.DecodeObject(raw, &c, "credit_kind", "installment_count", "initial_payment_required", "decision_ttl_seconds", "initial_payment_window_seconds", "max_financed_amount_minor", "grace_period_days", "reminder_lead_days"); err != nil {
		return c, t, err
	}
	if c.DecisionTTLSeconds < 1 || c.DecisionTTLSeconds > 3600 || c.InitialPaymentWindowSeconds > 3600 || c.MaxFinancedAmountMinor > math.MaxInt64 || c.ReminderLeadDays > MaxReminderLeadDays {
		return c, t, fmt.Errorf("checkout configuration exceeds supported bounds")
	}
	switch c.CreditKind {
	case model.PayInInstallmentsCreditKind:
		if c.InstallmentCount != 3 && c.InstallmentCount != 4 {
			return c, t, fmt.Errorf("unsupported installment count")
		}
		if c.InitialPaymentRequired {
			t = v1.New().Terms()
		} else {
			t = v2.New().Terms()
		}
	case model.PayNextMonthCreditKind:
		if c.InstallmentCount != 1 || c.InitialPaymentRequired {
			return c, t, fmt.Errorf("monthly credit requires one deferred payment")
		}
		t = v3.New().Terms()
	default:
		return c, t, fmt.Errorf("unsupported credit kind")
	}
	t.InstallmentCount = c.InstallmentCount
	t.DecisionTTL = time.Duration(c.DecisionTTLSeconds) * time.Second
	t.FirstInstallmentPaymentWindow = time.Duration(c.InitialPaymentWindowSeconds) * time.Second
	t.MaxFinancedAmountMinor = c.MaxFinancedAmountMinor
	t.FinancingMode = checkout.FullFinancingOnly
	t.Repayment.GracePeriodDays = c.GracePeriodDays
	t.Repayment.Reminder.LeadDays = c.ReminderLeadDays
	if err := checkout.ValidateTerms(t); err != nil {
		return c, t, err
	}
	return c, t, nil
}

func Family() dynamicpolicy.Family {
	return dynamicpolicy.Family{Scopes: []string{"global", "credit_owner", "credit_group", "merchant_profile"}, Code: FamilyCode, SchemaVersion: 1, Composition: dynamicpolicy.CompositionFirstMatch, EvaluatorVersion: "v1", Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["credit_kind","installment_count","initial_payment_required","decision_ttl_seconds","initial_payment_window_seconds","max_financed_amount_minor","grace_period_days","reminder_lead_days"],"properties":{"credit_kind":{"enum":["pay_in_installments","pay_next_month"]},"installment_count":{"enum":[1,3,4]},"initial_payment_required":{"type":"boolean"},"decision_ttl_seconds":{"type":"integer","minimum":1,"maximum":3600},"initial_payment_window_seconds":{"type":"integer","minimum":0,"maximum":3600},"max_financed_amount_minor":{"type":"integer","minimum":1,"maximum":9223372036854775807},"grace_period_days":{"type":"integer","minimum":0,"maximum":31},"reminder_lead_days":{"type":"integer","minimum":1,"maximum":27}}}`), Fields: map[string]condition.Kind{"credit_kind": condition.String, "currency": condition.String, "requested_amount_minor": condition.Integer}, ImplicitConditions: func(raw json.RawMessage) (*condition.Expression, error) {
		c, _, err := DecodeConfiguration(raw)
		if err != nil {
			return nil, err
		}
		kind, err := json.Marshal(c.CreditKind)
		if err != nil {
			return nil, err
		}
		return &condition.Expression{Field: "credit_kind", Operator: "eq", Value: kind}, nil
	}, Validate: func(raw json.RawMessage) error { _, _, err := DecodeConfiguration(raw); return err }}
}

func Facts(kind model.CreditKind, currency model.Currency, amount uint64) map[string]condition.Value {
	if amount > math.MaxInt64 {
		amount = math.MaxInt64
	}
	return map[string]condition.Value{"credit_kind": condition.StringValue(string(model.EffectiveCreditKind(kind))), "currency": condition.StringValue(string(currency)), "requested_amount_minor": condition.IntegerValue(int64(amount))}
}

func New(ref policy.Ref, raw json.RawMessage) (checkout.Policy, error) {
	c, t, err := DecodeConfiguration(raw)
	if err != nil {
		return nil, err
	}
	if ref.ID == "" || ref.Version == "" {
		return nil, fmt.Errorf("policy reference required")
	}
	if c.CreditKind == model.PayNextMonthCreditKind {
		return v3.NewConfigured(ref, t), nil
	}
	if c.InitialPaymentRequired {
		return v1.NewConfigured(ref, t), nil
	}
	return v2.NewConfigured(ref, t), nil
}
