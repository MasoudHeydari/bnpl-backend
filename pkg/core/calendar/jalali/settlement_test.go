package jalali_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
)

func TestSettlementDueAt_FifthOfNextMonth(t *testing.T) {
	t.Parallel()

	loc, err := time.LoadLocation("Asia/Tehran")
	require.NoError(t, err)

	// 1404-08-15 ≈ mid Aban 1404
	activation := time.Date(2025, time.November, 6, 15, 30, 0, 0, loc)
	due, err := jalali.SettlementDueAt(activation, 1, 5)
	require.NoError(t, err)

	local := due.In(loc)
	jy, jm, jd := jalali.ToJalali(local.Year(), int(local.Month()), local.Day())
	require.Equal(t, 1404, jy)
	require.Equal(t, 9, jm) // Azar
	require.Equal(t, 5, jd)
	require.Equal(t, 0, local.Hour())
}

func TestSettlementDueAt_YearBoundary(t *testing.T) {
	t.Parallel()

	loc, err := time.LoadLocation("Asia/Tehran")
	require.NoError(t, err)

	// Late Esfand → Farvardin next year day 5
	activation := time.Date(2026, time.March, 10, 12, 0, 0, 0, loc)
	due, err := jalali.SettlementDueAt(activation, 1, 5)
	require.NoError(t, err)

	local := due.In(loc)
	jy, jm, jd := jalali.ToJalali(local.Year(), int(local.Month()), local.Day())
	require.Equal(t, 5, jd)
	require.Equal(t, 1, jm)
	require.Equal(t, 1405, jy)
}

func TestSettlementDueAt_LeapEsfandClamp(t *testing.T) {
	t.Parallel()

	loc, err := time.LoadLocation("Asia/Tehran")
	require.NoError(t, err)

	// 1403 is leap (Esfand has 30 days). Request day 30 in leap Esfand.
	activationLeap := jalali.Date{Year: 1403, Month: 11, Day: 15}.ToTime(
		time.Date(2000, 1, 1, 12, 0, 0, 0, loc),
		loc,
	)
	dueLeap, err := jalali.SettlementDueAt(activationLeap, 1, 30)
	require.NoError(t, err)
	require.Equal(t, jalali.Date{Year: 1403, Month: 12, Day: 30}, jalali.FromTime(dueLeap.In(loc)))

	// 1402 is non-leap (Esfand has 29 days). Request day 30 clamps to 29.
	activationNonLeap := jalali.Date{Year: 1402, Month: 11, Day: 15}.ToTime(
		time.Date(2000, 1, 1, 12, 0, 0, 0, loc),
		loc,
	)
	dueNonLeap, err := jalali.SettlementDueAt(activationNonLeap, 1, 30)
	require.NoError(t, err)
	require.Equal(t, jalali.Date{Year: 1402, Month: 12, Day: 29}, jalali.FromTime(dueNonLeap.In(loc)))
}
