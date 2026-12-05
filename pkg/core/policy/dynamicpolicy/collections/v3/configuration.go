package v3

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
)

const FamilyCode = "collections"

// Configuration contains commercial terms only. Due-block, recovery and
// non-compounding arithmetic are code-owned financial invariants.
type Configuration struct {
	DefaultAfterDays     uint   `json:"default_after_days"`
	LateFeeRateNumerator uint64 `json:"late_fee_rate_numerator"`
}

func DecodeConfiguration(raw json.RawMessage) (Configuration, error) {
	var c Configuration
	if err := dynamicpolicy.DecodeObject(raw, &c, "default_after_days", "late_fee_rate_numerator"); err != nil {
		return c, err
	}
	if c.DefaultAfterDays > 3650 || c.LateFeeRateNumerator > LateFeeRateDenominator {
		return c, fmt.Errorf("collections terms out of bounds")
	}
	return c, nil
}

func Family() dynamicpolicy.Family {
	return dynamicpolicy.Family{Code: FamilyCode, SchemaVersion: 1, Composition: dynamicpolicy.CompositionFirstMatch, EvaluatorVersion: "v3", Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["default_after_days","late_fee_rate_numerator"],"properties":{"default_after_days":{"type":"integer","minimum":0,"maximum":3650},"late_fee_rate_numerator":{"type":"integer","minimum":0,"maximum":100000}}}`), Validate: func(raw json.RawMessage) error { _, err := DecodeConfiguration(raw); return err }}
}

// NewConfigured reconstructs the exact immutable rule used at origination.
func NewConfigured(ref policy.Ref, loc *time.Location, raw json.RawMessage) (Policy, error) {
	c, err := DecodeConfiguration(raw)
	if err != nil {
		return Policy{}, err
	}
	if loc == nil || ref.ID == "" || ref.Version == "" {
		return Policy{}, fmt.Errorf("collections reference and location required")
	}
	return Policy{location: loc, ref: ref, configuration: c}, nil
}

func (p Policy) Configuration() Configuration { return p.configuration }

// LateFee calculates floor(principal * rate / denominator) without overflowing
// uint64, even for the largest principal representable by the domain type.
func (p Policy) LateFee(principal uint64) uint64 {
	rate := p.configuration.LateFeeRateNumerator
	return principal/LateFeeRateDenominator*rate + (principal%LateFeeRateDenominator)*rate/LateFeeRateDenominator
}
