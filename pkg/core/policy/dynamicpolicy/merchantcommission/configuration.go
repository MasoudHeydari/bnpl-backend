package merchantcommission

import (
	"encoding/json"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

// FamilyCode identifies the merchant commission managed policy family.
const FamilyCode = "merchant_commission"

// Configuration holds channel-specific commission rates in basis points.
//
// default_rate_bps applies when purchase_channel is absent from channel_rates.
// An explicit zero in channel_rates overrides the default and is valid.
// currency is restricted to IRR for the current product.
type Configuration struct {
	DefaultRateBPS model.RateBPS            `json:"default_rate_bps"`
	ChannelRates   map[string]model.RateBPS `json:"channel_rates"`
	Currency       model.Currency           `json:"currency"`
}

// DecodeConfiguration rejects unknown fields and invalid rates/channels.
func DecodeConfiguration(raw json.RawMessage) (Configuration, error) {
	const op = "merchantcommission.DecodeConfiguration"

	var c Configuration
	if err := dynamicpolicy.DecodeObject(raw, &c, "default_rate_bps", "channel_rates", "currency"); err != nil {
		return c, fmt.Errorf("%s: %w", op, err)
	}

	if err := c.DefaultRateBPS.Validate(); err != nil {
		return c, fmt.Errorf("%s: default_rate_bps: %w", op, err)
	}

	if c.Currency != model.IRRCurrency {
		return c, fmt.Errorf("%s: currency %q is unsupported; only IRR is allowed", op, c.Currency)
	}

	if c.ChannelRates == nil {
		return c, fmt.Errorf("%s: channel_rates is required", op)
	}

	for channel, rate := range c.ChannelRates {
		if !model.PurchaseChannel(channel).IsValid() {
			return c, fmt.Errorf("%s: unknown purchase channel %q", op, channel)
		}

		if err := rate.Validate(); err != nil {
			return c, fmt.Errorf("%s: channel_rates[%s]: %w", op, channel, err)
		}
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
			"required":["default_rate_bps","channel_rates","currency"],
			"properties":{
				"default_rate_bps":{"type":"integer","minimum":0,"maximum":10000},
				"channel_rates":{
					"type":"object",
					"additionalProperties":{"type":"integer","minimum":0,"maximum":10000},
					"propertyNames":{"enum":["online","pos","payment_link"]}
				},
				"currency":{"enum":["IRR"]}
			}
		}`),
		Fields: map[string]condition.Kind{
			"purchase_channel":    condition.String,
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
func Facts(channel model.PurchaseChannel, financingPlanCode string, merchantProfileID model.MerchantProfileID) map[string]condition.Value {
	return map[string]condition.Value{
		"purchase_channel":    condition.StringValue(string(channel)),
		"financing_plan_code": condition.StringValue(financingPlanCode),
		"merchant_profile_id": condition.StringValue(merchantProfileID.String()),
	}
}

// NewConfigured constructs an immutable evaluator from a validated configuration.
func NewConfigured(ref policy.Ref, raw json.RawMessage) (Policy, error) {
	const op = "merchantcommission.NewConfigured"

	c, err := DecodeConfiguration(raw)
	if err != nil {
		return Policy{}, err
	}

	if ref.ID == "" || ref.Version == "" {
		return Policy{}, fmt.Errorf("%s: policy reference required", op)
	}

	return Policy{configuration: c, version: ref.String()}, nil
}
