package v1

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

// FamilyCode identifies the merchant settlement policy family.
const FamilyCode = "merchant_settlement"

// BusinessDayAdjustmentNone leaves the civil due date unchanged (current
// product). Future values (next/previous working day) are reserved and rejected
// until a holiday calendar exists.
const BusinessDayAdjustmentNone = "none"

// InstallmentShare describes one settlement installment template.
type InstallmentShare struct {
	MonthOffset int `json:"month_offset"`
	DayOfMonth  int `json:"day_of_month"`
	ShareBPS    int `json:"share_bps"`
}

// Configuration is the settlement schedule template.
type Configuration struct {
	BusinessDayAdjustment string             `json:"business_day_adjustment"`
	Installments          []InstallmentShare `json:"installments"`
}

// DecodeConfiguration validates and decodes configuration JSON.
func DecodeConfiguration(raw json.RawMessage) (Configuration, error) {
	var c Configuration
	err := dynamicpolicy.DecodeObject(raw, &c, "business_day_adjustment", "installments")
	if err != nil {
		return Configuration{}, err
	}

	if c.BusinessDayAdjustment != BusinessDayAdjustmentNone {
		return Configuration{}, fmt.Errorf(
			"business_day_adjustment %q is not implemented; only %q is allowed",
			c.BusinessDayAdjustment,
			BusinessDayAdjustmentNone,
		)
	}

	if len(c.Installments) == 0 {
		return Configuration{}, fmt.Errorf("installments must not be empty")
	}

	var sum int
	for i, share := range c.Installments {
		if share.MonthOffset < 1 {
			return Configuration{}, fmt.Errorf("installments[%d].month_offset must be >= 1", i)
		}

		if share.DayOfMonth < 1 || share.DayOfMonth > 31 {
			return Configuration{}, fmt.Errorf("installments[%d].day_of_month must be in [1, 31]", i)
		}

		if err := model.RateBPS(share.ShareBPS).Validate(); err != nil {
			return Configuration{}, fmt.Errorf("installments[%d].share_bps: %w", i, err)
		}

		if share.ShareBPS == 0 {
			return Configuration{}, fmt.Errorf("installments[%d].share_bps must be positive", i)
		}

		sum += share.ShareBPS
	}

	if sum != int(model.MaxRateBPS) {
		return Configuration{}, fmt.Errorf("installment share_bps must sum to 10000, got %d", sum)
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
		Schema:           json.RawMessage(`{"type":"object","additionalProperties":false,"required":["business_day_adjustment","installments"],"properties":{"business_day_adjustment":{"type":"string","enum":["none"]},"installments":{"type":"array","minItems":1,"items":{"type":"object","additionalProperties":false,"required":["month_offset","day_of_month","share_bps"],"properties":{"month_offset":{"type":"integer","minimum":1,"maximum":24},"day_of_month":{"type":"integer","minimum":1,"maximum":31},"share_bps":{"type":"integer","minimum":1,"maximum":10000}}}}}}`),
		Fields: map[string]condition.Kind{
			"purchase_channel": condition.String,
			"currency":         condition.String,
		},
		Validate: func(raw json.RawMessage) error {
			_, err := DecodeConfiguration(raw)

			return err
		},
	}
}

// Policy is a bound settlement schedule configuration.
type Policy struct {
	configuration Configuration
	ref           policy.Ref
}

// NewConfigured binds a published configuration to a policy reference.
func NewConfigured(ref policy.Ref, raw json.RawMessage) (Policy, error) {
	const op = "merchantsettlement.v1.NewConfigured"

	if ref.ID == "" || ref.Version == "" {
		return Policy{}, fmt.Errorf("%s: policy reference required", op)
	}

	c, err := DecodeConfiguration(raw)
	if err != nil {
		return Policy{}, fmt.Errorf("%s: %w", op, err)
	}

	return Policy{configuration: c, ref: ref}, nil
}

// DefaultSingleNextMonthFifth returns the current product default schedule.
func DefaultSingleNextMonthFifth() Configuration {
	return Configuration{
		BusinessDayAdjustment: BusinessDayAdjustmentNone,
		Installments: []InstallmentShare{{
			MonthOffset: 1,
			DayOfMonth:  5,
			ShareBPS:    int(model.MaxRateBPS),
		}},
	}
}

// Ref returns the bound policy identity.
func (p Policy) Ref() policy.Ref { return p.ref }

// Configuration returns the bound schedule.
func (p Policy) Configuration() Configuration { return p.configuration }

// ScheduledDue describes one computed settlement installment.
type ScheduledDue struct {
	Sequence    int
	ShareBPS    model.RateBPS
	AmountMinor uint64
	DueAt       time.Time
}

// BuildSchedule splits netAmount across template shares with remainder on the
// last installment and computes Jalali due dates from activationRecognizedAt.
func (p Policy) BuildSchedule(activationRecognizedAt time.Time, netAmount uint64) ([]ScheduledDue, error) {
	const op = "merchantsettlement.v1.Policy.BuildSchedule"

	if err := model.ValidateNonNegativeAmountMinor(netAmount); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	shares := p.configuration.Installments
	out := make([]ScheduledDue, 0, len(shares))
	var allocated uint64

	for i, share := range shares {
		var amount uint64
		var err error

		if i == len(shares)-1 {
			amount, err = model.SubtractAmountMinor(netAmount, allocated)
			if err != nil {
				return nil, fmt.Errorf("%s: remainder: %w", op, err)
			}
		} else {
			amount, err = model.ApplyBPS(netAmount, model.RateBPS(share.ShareBPS))
			if err != nil {
				return nil, fmt.Errorf("%s: share %d: %w", op, i+1, err)
			}

			allocated, err = model.AddAmountMinor(allocated, amount)
			if err != nil {
				return nil, fmt.Errorf("%s: allocate share %d: %w", op, i+1, err)
			}
		}

		dueAt, err := jalali.SettlementDueAt(activationRecognizedAt, share.MonthOffset, share.DayOfMonth)
		if err != nil {
			return nil, fmt.Errorf("%s: due %d: %w", op, i+1, err)
		}

		out = append(out, ScheduledDue{
			Sequence:    i + 1,
			ShareBPS:    model.RateBPS(share.ShareBPS),
			AmountMinor: amount,
			DueAt:       dueAt,
		})
	}

	return out, nil
}
