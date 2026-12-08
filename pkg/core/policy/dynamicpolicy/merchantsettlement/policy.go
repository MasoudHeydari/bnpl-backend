package merchantsettlement

import (
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ScheduleItem is one computed settlement due date and share.
type ScheduleItem struct {
	DueAt       time.Time     `json:"due_at"`
	ShareBPS    model.RateBPS `json:"share_bps"`
	MonthOffset int           `json:"month_offset"`
	DayOfMonth  int           `json:"day_of_month"`
}

// Evaluation is the settlement schedule relative to an activation instant.
type Evaluation struct {
	Items         []ScheduleItem `json:"items"`
	PolicyVersion string         `json:"policy_version"`
}

// Evaluator computes a settlement schedule for a captured purchase.
type Evaluator interface {
	Evaluate(time.Time) (Evaluation, error)
}

// Policy is an immutable merchant settlement schedule evaluator.
type Policy struct {
	configuration Configuration
	version       string
}

// Configuration returns the bound schedule template.
func (p Policy) Configuration() Configuration { return p.configuration }

// Evaluate builds due dates in Asia/Tehran from activationAt.
//
// Each installment due date is day_of_month of (activation Jalali month +
// month_offset). When the target month is shorter than day_of_month, the day
// is clamped to the last day of that month (including non-leap Esfand).
func (p Policy) Evaluate(activationAt time.Time) (Evaluation, error) {
	const op = "merchantsettlement.Policy.Evaluate"

	if activationAt.IsZero() {
		return Evaluation{}, fmt.Errorf("%s: activation_at is required", op)
	}

	items := make([]ScheduleItem, 0, len(p.configuration.Installments))
	for i, tmpl := range p.configuration.Installments {
		due, err := jalali.SettlementDueAt(activationAt, tmpl.MonthOffset, tmpl.DayOfMonth)
		if err != nil {
			return Evaluation{}, fmt.Errorf("%s: installments[%d]: %w", op, i, err)
		}

		items = append(items, ScheduleItem{
			DueAt:       due,
			ShareBPS:    tmpl.ShareBPS,
			MonthOffset: tmpl.MonthOffset,
			DayOfMonth:  tmpl.DayOfMonth,
		})
	}

	return Evaluation{Items: items, PolicyVersion: p.version}, nil
}
