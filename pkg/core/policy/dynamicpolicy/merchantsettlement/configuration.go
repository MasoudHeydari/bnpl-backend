package merchantsettlement

import (
	"encoding/json"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

// FamilyCode identifies the merchant settlement managed policy family.
const FamilyCode = "merchant_settlement"

// BusinessDayAdjustmentNone leaves civil due dates unadjusted.
const BusinessDayAdjustmentNone = "none"

// InstallmentTemplate is one settlement split relative to activation.
type InstallmentTemplate struct {
	MonthOffset int           `json:"month_offset"`
	DayOfMonth  int           `json:"day_of_month"`
	ShareBPS    model.RateBPS `json:"share_bps"`
}

// Configuration describes the settlement schedule template.
//
// installments share_bps values must sum to 10000. business_day_adjustment
// currently accepts only "none"; other values are rejected.
type Configuration struct {
	Installments          []InstallmentTemplate `json:"installments"`
	BusinessDayAdjustment string                `json:"business_day_adjustment"`
}

// DecodeConfiguration rejects unknown fields and invalid schedule templates.
func DecodeConfiguration(raw json.RawMessage) (Configuration, error) {
	const op = "merchantsettlement.DecodeConfiguration"

	var c Configuration
	if err := dynamicpolicy.DecodeObject(raw, &c, "installments", "business_day_adjustment"); err != nil {
		return c, fmt.Errorf("%s: %w", op, err)
	}

	if len(c.Installments) == 0 {
		return c, fmt.Errorf("%s: installments are required", op)
	}

	if c.BusinessDayAdjustment != BusinessDayAdjustmentNone {
		return c, fmt.Errorf(
			"%s: business_day_adjustment %q is unsupported; only %q is allowed",
			op,
			c.BusinessDayAdjustment,
			BusinessDayAdjustmentNone,
		)
	}

	var sum model.RateBPS
	for i, item := range c.Installments {
		if item.MonthOffset < 0 {
			return c, fmt.Errorf("%s: installments[%d].month_offset must be >= 0", op, i)
		}

		if item.DayOfMonth < 1 || item.DayOfMonth > 31 {
			return c, fmt.Errorf("%s: installments[%d].day_of_month must be in [1, 31]", op, i)
		}

		if err := item.ShareBPS.Validate(); err != nil {
			return c, fmt.Errorf("%s: installments[%d].share_bps: %w", op, i, err)
		}

		if item.ShareBPS == 0 {
			return c, fmt.Errorf("%s: installments[%d].share_bps must be > 0", op, i)
		}

		sum += item.ShareBPS
		if sum > model.MaxRateBPS {
			return c, fmt.Errorf("%s: share_bps sum exceeds %d", op, model.MaxRateBPS)
		}
	}

	if sum != model.MaxRateBPS {
		return c, fmt.Errorf("%s: share_bps sum %d must equal %d", op, sum, model.MaxRateBPS)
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
		Scopes:           []string{"global", dynamicpolicy.SalesChannelTypeScope, "merchant_profile", dynamicpolicy.AcceptancePointScope},
		ScopePrecedence:  []string{dynamicpolicy.AcceptancePointScope, "merchant_profile", dynamicpolicy.SalesChannelTypeScope, "global"},
		Schema: json.RawMessage(`{
			"type":"object",
			"additionalProperties":false,
			"required":["installments","business_day_adjustment"],
			"properties":{
				"installments":{
					"type":"array",
					"minItems":1,
					"items":{
						"type":"object",
						"additionalProperties":false,
						"required":["month_offset","day_of_month","share_bps"],
						"properties":{
							"month_offset":{"type":"integer","minimum":0},
							"day_of_month":{"type":"integer","minimum":1,"maximum":31},
							"share_bps":{"type":"integer","minimum":1,"maximum":10000}
						}
					}
				},
				"business_day_adjustment":{"enum":["none"]}
			}
		}`),
		Fields: map[string]condition.Kind{
			"merchant_profile_id": condition.String,
			"financing_plan_code": condition.String,
		},
		Validate: func(raw json.RawMessage) error {
			_, err := DecodeConfiguration(raw)
			return err
		},
	}
}

// Facts builds condition facts for resolution and simulation.
func Facts(merchantProfileID model.MerchantProfileID, financingPlanCode string) map[string]condition.Value {
	return map[string]condition.Value{
		"merchant_profile_id": condition.StringValue(merchantProfileID.String()),
		"financing_plan_code": condition.StringValue(financingPlanCode),
	}
}

// NewConfigured constructs an immutable evaluator from a validated configuration.
func NewConfigured(ref policy.Ref, raw json.RawMessage) (Policy, error) {
	const op = "merchantsettlement.NewConfigured"

	c, err := DecodeConfiguration(raw)
	if err != nil {
		return Policy{}, err
	}

	if ref.ID == "" || ref.Version == "" {
		return Policy{}, fmt.Errorf("%s: policy reference required", op)
	}

	return Policy{configuration: c, version: ref.String()}, nil
}
