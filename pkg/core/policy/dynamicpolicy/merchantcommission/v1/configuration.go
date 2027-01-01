package v1

import (
	"encoding/json"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

// FamilyCode identifies the merchant commission policy family.
const FamilyCode = "merchant_commission"

// Configuration holds per-channel commission rates in basis points.
//
// Channel keys must be wire values: online, pos (in_person), payment_link.
// An explicit zero rate is valid and means no commission for that channel.
type Configuration struct {
	OnlineBPS      int `json:"online_rate_bps"`
	POSBPS         int `json:"pos_rate_bps"`
	PaymentLinkBPS int `json:"payment_link_rate_bps"`
}

// DecodeConfiguration validates and decodes configuration JSON.
func DecodeConfiguration(raw json.RawMessage) (Configuration, error) {
	var c Configuration
	err := dynamicpolicy.DecodeObject(
		raw,
		&c,
		"online_rate_bps",
		"pos_rate_bps",
		"payment_link_rate_bps",
	)
	if err != nil {
		return Configuration{}, err
	}

	for _, rate := range []int{c.OnlineBPS, c.POSBPS, c.PaymentLinkBPS} {
		if err := model.RateBPS(rate).Validate(); err != nil {
			return Configuration{}, err
		}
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
		Scopes:           []string{"global", dynamicpolicy.SalesChannelTypeScope, "merchant_profile", dynamicpolicy.AcceptancePointScope},
		ScopePrecedence:  []string{dynamicpolicy.AcceptancePointScope, "merchant_profile", dynamicpolicy.SalesChannelTypeScope, "global"},
		Schema:           json.RawMessage(`{"type":"object","additionalProperties":false,"required":["online_rate_bps","pos_rate_bps","payment_link_rate_bps"],"properties":{"online_rate_bps":{"type":"integer","minimum":0,"maximum":10000},"pos_rate_bps":{"type":"integer","minimum":0,"maximum":10000},"payment_link_rate_bps":{"type":"integer","minimum":0,"maximum":10000}}}`),
		Fields: map[string]condition.Kind{
			"purchase_channel":    condition.String,
			"financing_plan_code": condition.String,
			"currency":            condition.String,
		},
		Validate: func(raw json.RawMessage) error {
			_, err := DecodeConfiguration(raw)

			return err
		},
	}
}

// Policy is a bound merchant commission configuration.
type Policy struct {
	configuration Configuration
	ref           policy.Ref
}

// NewConfigured binds a published configuration to a policy reference.
func NewConfigured(ref policy.Ref, raw json.RawMessage) (Policy, error) {
	const op = "merchantcommission.v1.NewConfigured"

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

// RateBPS returns the commission rate for the purchase channel.
func (p Policy) RateBPS(channel model.PurchaseChannel) (model.RateBPS, error) {
	const op = "merchantcommission.v1.Policy.RateBPS"

	switch channel {
	case model.OnlinePurchaseChannel:
		return model.RateBPS(p.configuration.OnlineBPS), nil

	case model.POSPurchaseChannel:
		return model.RateBPS(p.configuration.POSBPS), nil

	case model.PaymentLinkPurchaseChannel:
		return model.RateBPS(p.configuration.PaymentLinkBPS), nil

	default:
		return 0, fmt.Errorf("%s: unsupported purchase channel %q", op, channel)
	}
}
