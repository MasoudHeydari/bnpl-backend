package v1

import (
	"encoding/json"
	"fmt"
	"math"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning"
)

// FamilyCode identifies the business-owned merchant onboarding family.
const FamilyCode = "merchant_provisioning"

// Configuration exposes commercial ceilings while preserving the existing
// evaluator's currency, funding, settlement and declaration invariants.
type Configuration struct {
	MaxAmountMinor     uint64 `json:"max_amount_minor"`
	MaxTenureMonths    uint   `json:"max_tenure_months"`
	EnableInstallments bool   `json:"enable_installments"`
	EnableMonthly      bool   `json:"enable_monthly"`
}

// DecodeConfiguration rejects unsupported fields and invalid business limits.
func DecodeConfiguration(raw json.RawMessage) (Configuration, error) {
	var c Configuration
	if err := dynamicpolicy.DecodeObject(raw, &c, "max_amount_minor", "max_tenure_months", "enable_installments", "enable_monthly"); err != nil {
		return c, err
	}

	if c.MaxAmountMinor == 0 || c.MaxAmountMinor > math.MaxInt64 || c.MaxTenureMonths == 0 || c.MaxTenureMonths > 120 {
		return c, fmt.Errorf("invalid merchant provisioning limits")
	}

	return c, nil
}

// Family advertises the exact supported schema and conditions to the admin UI.
func Family() dynamicpolicy.Family {
	return dynamicpolicy.Family{
		Factory: dynamicpolicy.ConfiguredFactory(NewConfigured),
		Code:    FamilyCode, SchemaVersion: 1, Composition: dynamicpolicy.CompositionFirstMatch, EvaluatorVersion: "v1", Schema: json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": [
    "max_amount_minor",
    "max_tenure_months",
    "enable_installments",
    "enable_monthly"
  ],
  "properties": {
    "max_amount_minor": {
      "type": "integer",
      "minimum": 1,
      "maximum": 9223372036854775807
    },
    "max_tenure_months": {
      "type": "integer",
      "minimum": 1,
      "maximum": 120
    },
    "enable_installments": {
      "type": "boolean"
    },
    "enable_monthly": {
      "type": "boolean"
    }
  }
}`),
		Fields:   map[string]condition.Kind{"declaration.max_amount_minor": condition.Integer, "declaration.max_tenure_months": condition.Integer, "declaration.currency": condition.String},
		Validate: func(raw json.RawMessage) error { _, err := DecodeConfiguration(raw); return err },
	}
}

// Facts exposes only fields already obtained from the authoritative Merchant reference.
func Facts(d model.MerchantSelfDeclaration) map[string]condition.Value {
	amount := d.MaxAmountMinor
	if amount > math.MaxInt64 {
		amount = math.MaxInt64
	}

	tenure := uint64(d.MaxTenureMonths)
	if tenure > math.MaxInt64 {
		tenure = math.MaxInt64
	}

	return map[string]condition.Value{"declaration.max_amount_minor": condition.IntegerValue(int64(amount)), "declaration.max_tenure_months": condition.IntegerValue(int64(tenure)), "declaration.currency": condition.StringValue(string(d.Currency))}
}

// NewConfigured constructs an immutable evaluator from a validated published version.
func NewConfigured(ref policy.Ref, raw json.RawMessage) (merchantprovisioning.Policy, error) {
	c, err := DecodeConfiguration(raw)
	if err != nil {
		return nil, err
	}

	if ref.ID == "" || ref.Version == "" {
		return nil, fmt.Errorf("policy ref required")
	}

	return policyV1{ref: ref, config: c}, nil
}
