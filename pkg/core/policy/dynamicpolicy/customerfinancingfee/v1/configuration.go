package v1

import (
	"encoding/json"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

// FamilyCode identifies the customer financing fee policy family.
const FamilyCode = "customer_financing_fee"

// Configuration holds explicit first and subsequent installment fee rates.
//
// Zero is a valid explicit rate. First-installment non-zero is supported for
// future product changes without schema redesign.
type Configuration struct {
	FirstInstallmentRateBPS       int `json:"first_installment_rate_bps"`
	SubsequentInstallmentRateBPS  int `json:"subsequent_installment_rate_bps"`
}

// DecodeConfiguration validates and decodes configuration JSON.
func DecodeConfiguration(raw json.RawMessage) (Configuration, error) {
	var c Configuration
	err := dynamicpolicy.DecodeObject(
		raw,
		&c,
		"first_installment_rate_bps",
		"subsequent_installment_rate_bps",
	)
	if err != nil {
		return Configuration{}, err
	}

	if err := model.RateBPS(c.FirstInstallmentRateBPS).Validate(); err != nil {
		return Configuration{}, err
	}

	if err := model.RateBPS(c.SubsequentInstallmentRateBPS).Validate(); err != nil {
		return Configuration{}, err
	}

	return c, nil
}

// Family returns the managed-policy family descriptor.
func Family() dynamicpolicy.Family {
	return dynamicpolicy.Family{
		Code:             FamilyCode,
		SchemaVersion:    1,
		Composition:      dynamicpolicy.CompositionFirstMatch,
		EvaluatorVersion: "v1",
		Scopes:          []string{"global", "credit_owner", "credit_group", "merchant_profile"},
		ScopePrecedence: []string{"credit_owner", "credit_group", "merchant_profile", "global"},
		Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["first_installment_rate_bps","subsequent_installment_rate_bps"],"properties":{"first_installment_rate_bps":{"type":"integer","minimum":0,"maximum":10000},"subsequent_installment_rate_bps":{"type":"integer","minimum":0,"maximum":10000}}}`),
		Fields: map[string]condition.Kind{
			"credit_kind":         condition.String,
			"installment_count":   condition.Integer,
			"financing_plan_code": condition.String,
			"currency":            condition.String,
		},
		Validate: func(raw json.RawMessage) error {
			_, err := DecodeConfiguration(raw)

			return err
		},
	}
}

// Policy is a bound customer financing fee configuration.
type Policy struct {
	configuration Configuration
	ref           policy.Ref
}

// NewConfigured binds a published configuration to a policy reference.
func NewConfigured(ref policy.Ref, raw json.RawMessage) (Policy, error) {
	const op = "customerfinancingfee.v1.NewConfigured"

	if ref.ID == "" || ref.Version == "" {
		return Policy{}, fmt.Errorf("%s: policy reference required", op)
	}

	c, err := DecodeConfiguration(raw)
	if err != nil {
		return Policy{}, fmt.Errorf("%s: %w", op, err)
	}

	return Policy{configuration: c, ref: ref}, nil
}

// Ref returns the bound policy identity.
func (p Policy) Ref() policy.Ref { return p.ref }

// Configuration returns the bound rates.
func (p Policy) Configuration() Configuration { return p.configuration }

// RateBPS returns the fee rate for a 1-based installment order.
func (p Policy) RateBPS(installmentOrder int) (model.RateBPS, error) {
	const op = "customerfinancingfee.v1.Policy.RateBPS"

	if installmentOrder < 1 {
		return 0, fmt.Errorf("%s: installment order must be >= 1", op)
	}

	if installmentOrder == 1 {
		return model.RateBPS(p.configuration.FirstInstallmentRateBPS), nil
	}

	return model.RateBPS(p.configuration.SubsequentInstallmentRateBPS), nil
}

// FeeForPrincipal applies the rate for installmentOrder to principalMinor.
func (p Policy) FeeForPrincipal(installmentOrder int, principalMinor uint64) (uint64, error) {
	const op = "customerfinancingfee.v1.Policy.FeeForPrincipal"

	rate, err := p.RateBPS(installmentOrder)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}

	fee, err := model.ApplyBPS(principalMinor, rate)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}

	return fee, nil
}
