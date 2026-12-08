package v1

import (
	"encoding/json"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
)

const FamilyCode = "repayment_reminder"

// Configuration changes dispatch windows only. Notification identity, template
// mapping, pending-payment suppression and contractual lead/grace remain fixed.
type Configuration struct {
	PreDueHour   int `json:"pre_due_hour"`
	DueTodayHour int `json:"due_today_hour"`
	GraceHour    int `json:"grace_hour"`
}

func DecodeConfiguration(raw json.RawMessage) (Configuration, error) {
	var c Configuration
	if err := dynamicpolicy.DecodeObject(raw, &c, "pre_due_hour", "due_today_hour", "grace_hour"); err != nil {
		return c, err
	}

	for _, h := range []int{c.PreDueHour, c.DueTodayHour, c.GraceHour} {
		if h < 0 || h > 23 {
			return c, fmt.Errorf("reminder hour must be between 0 and 23")
		}
	}

	return c, nil
}

func Family() dynamicpolicy.Family {
	return dynamicpolicy.Family{
		Factory: dynamicpolicy.ConfiguredFactory[Evaluator](func(ref policy.Ref, raw json.RawMessage) (Evaluator, error) { return NewConfigured(ref, raw) }),
		Code:    FamilyCode, SchemaVersion: 1, Composition: dynamicpolicy.CompositionFirstMatch, EvaluatorVersion: "v1", Schema: json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": [
    "pre_due_hour",
    "due_today_hour",
    "grace_hour"
  ],
  "properties": {
    "pre_due_hour": {
      "type": "integer",
      "minimum": 0,
      "maximum": 23
    },
    "due_today_hour": {
      "type": "integer",
      "minimum": 0,
      "maximum": 23
    },
    "grace_hour": {
      "type": "integer",
      "minimum": 0,
      "maximum": 23
    }
  }
}`),
		Validate: func(raw json.RawMessage) error { _, err := DecodeConfiguration(raw); return err },
	}
}

func NewConfigured(ref policy.Ref, raw json.RawMessage) (Policy, error) {
	c, err := DecodeConfiguration(raw)
	if err != nil {
		return Policy{}, err
	}

	if ref.ID == "" || ref.Version == "" {
		return Policy{}, fmt.Errorf("policy reference required")
	}

	return Policy{configuration: c, version: ref.String()}, nil
}
