package customerfinancingfee

import (
	"encoding/json"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

// FamilyCode identifies the customer financing fee managed policy family.
const FamilyCode = "customer_financing_fee"

// Configuration holds installment-order financing fee rates in basis points.
//
// first_installment_rate_bps is required and may be explicitly zero.
// subsequent_installment_rate_bps applies to every installment_order >= 2.
// currency is restricted to IRR for the current product.
type Configuration struct {
	FirstInstallmentRateBPS      model.RateBPS  `json:"first_installment_rate_bps"`
	SubsequentInstallmentRateBPS model.RateBPS  `json:"subsequent_installment_rate_bps"`
	Currency                     model.Currency `json:"currency"`
}

// DecodeConfiguration rejects unknown fields and invalid rates.
func DecodeConfiguration(raw json.RawMessage) (Configuration, error) {
	const op = "customerfinancingfee.DecodeConfiguration"

	var c Configuration
	if err := dynamicpolicy.DecodeObject(
		raw,
		&c,
		"first_installment_rate_bps",
		"subsequent_installment_rate_bps",
		"currency",
	); err != nil {
		return c, fmt.Errorf("%s: %w", op, err)
	}

	if err := c.FirstInstallmentRateBPS.Validate(); err != nil {
		return c, fmt.Errorf("%s: first_installment_rate_bps: %w", op, err)
	}

	if err := c.SubsequentInstallmentRateBPS.Validate(); err != nil {
		return c, fmt.Errorf("%s: subsequent_installment_rate_bps: %w", op, err)
	}

	if c.Currency != model.IRRCurrency {
		return c, fmt.Errorf("%s: currency %q is unsupported; only IRR is allowed", op, c.Currency)
	}

	return c, nil
}

// Family advertises the schema and condition fields to Policy Maker.
func Family() dynamicpolicy.Family {
	return dynamicpolicy.Family{Factory: dynamicpolicy.ConfiguredFactory[Evaluator](func(ref policy.Ref, raw json.RawMessage) (Evaluator, error) { return NewConfigured(ref, raw) }),
		Code:             FamilyCode,
		SchemaVersion:    1,
		EvaluatorVersion: "v1",
		Composition:      dynamicpolicy.CompositionFirstMatch,
		Scopes:           []string{"global", "merchant_profile", "credit_owner", "credit_group"},
		// Provisional until product confirms merchant_profile vs credit_group.
		ScopePrecedence: []string{"credit_owner", "credit_group", "merchant_profile", "global"},
		Schema: json.RawMessage(`{
			"type":"object",
			"additionalProperties":false,
			"required":["first_installment_rate_bps","subsequent_installment_rate_bps","currency"],
			"properties":{
				"first_installment_rate_bps":{"type":"integer","minimum":0,"maximum":10000},
				"subsequent_installment_rate_bps":{"type":"integer","minimum":0,"maximum":10000},
				"currency":{"enum":["IRR"]}
			}
		}`),
		Fields: map[string]condition.Kind{
			"installment_order":   condition.Integer,
			"financing_plan_code": condition.String,
			"merchant_profile_id": condition.String,
		},
		Validate: func(raw json.RawMessage) error {
			_, err := DecodeConfiguration(raw)
			return err
		},
	}
}

// Facts builds condition facts for resolution and simulation.
func Facts(installmentOrder int, financingPlanCode string, merchantProfileID model.MerchantProfileID) map[string]condition.Value {
	return map[string]condition.Value{
		"installment_order":   condition.IntegerValue(int64(installmentOrder)),
		"financing_plan_code": condition.StringValue(financingPlanCode),
		"merchant_profile_id": condition.StringValue(merchantProfileID.String()),
	}
}

// NewConfigured constructs an immutable evaluator from a validated configuration.
func NewConfigured(ref policy.Ref, raw json.RawMessage) (Policy, error) {
	const op = "customerfinancingfee.NewConfigured"

	c, err := DecodeConfiguration(raw)
	if err != nil {
		return Policy{}, err
	}

	if ref.ID == "" || ref.Version == "" {
		return Policy{}, fmt.Errorf("%s: policy reference required", op)
	}

	return Policy{configuration: c, version: ref.String(), ref: ref}, nil
}
