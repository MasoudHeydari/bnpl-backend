package initialcreditlimit

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

const FamilyCode = "initial_credit_limit"

// Configuration supplies monetary guardrails to the existing allocation flow.
// A configured default amount is not a credit assessment or an approval.
type Configuration struct {
	DefaultAmountMinor uint64 `json:"default_amount_minor"`
	MaxAmountMinor     uint64 `json:"max_amount_minor"`
	ValidDays          uint   `json:"valid_days"`
}

func DecodeConfiguration(raw json.RawMessage) (Configuration, error) {
	var c Configuration
	if err := dynamicpolicy.DecodeObject(raw, &c, "default_amount_minor", "max_amount_minor", "valid_days"); err != nil {
		return c, err
	}

	if c.DefaultAmountMinor == 0 || c.DefaultAmountMinor > c.MaxAmountMinor || c.MaxAmountMinor > math.MaxInt64 || c.ValidDays < 1 || c.ValidDays > 3650 {
		return c, fmt.Errorf("invalid initial credit terms")
	}

	return c, nil
}

func Family() dynamicpolicy.Family {
	return dynamicpolicy.Family{Factory: dynamicpolicy.ConfiguredFactory(NewConfigured),
		Code:             FamilyCode,
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Composition:      dynamicpolicy.CompositionFirstMatch,
		Scopes:           []string{"global", "credit_owner", "credit_group"},
		// Owner beats group; global is the fallback. Priority never crosses scopes.
		ScopePrecedence: []string{"credit_owner", "credit_group", "global"},
		Schema:          json.RawMessage(`{"type":"object","additionalProperties":false,"required":["default_amount_minor","max_amount_minor","valid_days"],"properties":{"default_amount_minor":{"type":"integer","minimum":1,"maximum":9223372036854775807},"max_amount_minor":{"type":"integer","minimum":1,"maximum":9223372036854775807},"valid_days":{"type":"integer","minimum":1,"maximum":3650}}}`),
		Fields:          map[string]condition.Kind{"credit_kind": condition.String, "currency": condition.String, "allocation_scope": condition.String},
		Validate:        func(raw json.RawMessage) error { _, err := DecodeConfiguration(raw); return err },
	}
}

func Facts(kind model.CreditKind, currency model.Currency, scope model.CreditAllocationScope) map[string]condition.Value {
	return map[string]condition.Value{"credit_kind": condition.StringValue(string(kind)), "currency": condition.StringValue(string(currency)), "allocation_scope": condition.StringValue(string(scope))}
}

type configuredPolicy struct {
	ref   policy.Ref
	terms Terms
}

func (p configuredPolicy) Ref() policy.Ref { return p.ref }
func (p configuredPolicy) Terms() Terms    { return p.terms }

func NewConfigured(ref policy.Ref, raw json.RawMessage) (Policy, error) {
	c, err := DecodeConfiguration(raw)
	if err != nil {
		return nil, err
	}

	if ref.ID == "" || ref.Version == "" {
		return nil, fmt.Errorf("policy reference required")
	}

	return configuredPolicy{ref, Terms{DefaultAmountMinor: c.DefaultAmountMinor, MaxAmountMinor: c.MaxAmountMinor, Currency: model.IRRCurrency, ValidFor: time.Duration(c.ValidDays) * 24 * time.Hour, ApprovalReasonCode: "INITIAL_CREDIT_LIMIT_POLICY_APPROVED"}}, nil
}
