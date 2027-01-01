package jalali

import (
	"fmt"
	"time"
)

// SettlementDueAt returns 00:00:00 Asia/Tehran on dayOfMonth of the Jalali
// month that is monthOffset months after the activation instant's Jalali month.
//
// dayOfMonth is clamped to the last day of the target month. monthOffset must
// be >= 0. Holidays are intentionally ignored — the civil due date stays fixed
// even when execution retries later.
func SettlementDueAt(activation time.Time, monthOffset int, dayOfMonth int) (time.Time, error) {
	const op = "jalali.SettlementDueAt"

	if activation.IsZero() {
		return time.Time{}, fmt.Errorf("%s: activation is required", op)
	}

	if monthOffset < 0 {
		return time.Time{}, fmt.Errorf("%s: month_offset must be >= 0", op)
	}

	if dayOfMonth < 1 || dayOfMonth > 31 {
		return time.Time{}, fmt.Errorf("%s: day_of_month must be in [1, 31]", op)
	}

	loc, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		return time.Time{}, fmt.Errorf("%s: load Asia/Tehran: %w", op, err)
	}

	local := activation.In(loc)
	shifted := AddMonthsClamped(local, monthOffset)
	parts := FromTime(shifted)

	dim := DaysInMonth(parts.Year, parts.Month)
	day := dayOfMonth
	if day > dim {
		day = dim
	}

	return Date{Year: parts.Year, Month: parts.Month, Day: day}.ToTime(
		time.Date(2000, time.January, 1, 0, 0, 0, 0, loc),
		loc,
	), nil
}
