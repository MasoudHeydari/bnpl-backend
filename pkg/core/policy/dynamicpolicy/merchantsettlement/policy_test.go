package merchantsettlement_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
)

func TestDecodeConfiguration_ShareSumAndAdjustment(t *testing.T) {
	t.Parallel()

	_, err := merchantsettlement.DecodeConfiguration(json.RawMessage(`{
		"installments":[{"month_offset":1,"day_of_month":5,"share_bps":5000}],
		"business_day_adjustment":"none"
	}`))
	require.Error(t, err)

	_, err = merchantsettlement.DecodeConfiguration(json.RawMessage(`{
		"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],
		"business_day_adjustment":"next_business_day"
	}`))
	require.Error(t, err)

	cfg, err := merchantsettlement.DecodeConfiguration(json.RawMessage(`{
		"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],
		"business_day_adjustment":"none"
	}`))
	require.NoError(t, err)
	require.Len(t, cfg.Installments, 1)
	require.Equal(t, model.RateBPS(10000), cfg.Installments[0].ShareBPS)
}

func TestEvaluate_FifthOfNextMonthYearBoundaryAndLeapEsfand(t *testing.T) {
	t.Parallel()

	loc, err := time.LoadLocation("Asia/Tehran")
	require.NoError(t, err)

	p, err := merchantsettlement.NewConfigured(
		policy.Ref{ID: "sim", Version: "v1"},
		json.RawMessage(`{
			"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],
			"business_day_adjustment":"none"
		}`),
	)
	require.NoError(t, err)

	// Mid-year: 5th of next Jalali month.
	activation := time.Date(2025, time.November, 6, 15, 30, 0, 0, loc)
	eval, err := p.Evaluate(activation)
	require.NoError(t, err)
	require.Len(t, eval.Items, 1)
	require.Equal(t, jalali.Date{Year: 1404, Month: 9, Day: 5}, jalali.FromTime(eval.Items[0].DueAt.In(loc)))

	// Year boundary: Esfand → Farvardin day 5.
	yearBoundary := time.Date(2026, time.March, 10, 12, 0, 0, 0, loc)
	eval, err = p.Evaluate(yearBoundary)
	require.NoError(t, err)
	require.Equal(t, jalali.Date{Year: 1405, Month: 1, Day: 5}, jalali.FromTime(eval.Items[0].DueAt.In(loc)))

	// Leap Esfand clamp for day 30.
	clampPolicy, err := merchantsettlement.NewConfigured(
		policy.Ref{ID: "sim", Version: "v1"},
		json.RawMessage(`{
			"installments":[{"month_offset":1,"day_of_month":30,"share_bps":10000}],
			"business_day_adjustment":"none"
		}`),
	)
	require.NoError(t, err)

	leapActivation := jalali.Date{Year: 1403, Month: 11, Day: 15}.ToTime(
		time.Date(2000, 1, 1, 12, 0, 0, 0, loc),
		loc,
	)
	eval, err = clampPolicy.Evaluate(leapActivation)
	require.NoError(t, err)
	require.Equal(t, jalali.Date{Year: 1403, Month: 12, Day: 30}, jalali.FromTime(eval.Items[0].DueAt.In(loc)))

	nonLeapActivation := jalali.Date{Year: 1402, Month: 11, Day: 15}.ToTime(
		time.Date(2000, 1, 1, 12, 0, 0, 0, loc),
		loc,
	)
	eval, err = clampPolicy.Evaluate(nonLeapActivation)
	require.NoError(t, err)
	require.Equal(t, jalali.Date{Year: 1402, Month: 12, Day: 29}, jalali.FromTime(eval.Items[0].DueAt.In(loc)))
}

func TestEvaluate_SplitShares(t *testing.T) {
	t.Parallel()

	p, err := merchantsettlement.NewConfigured(
		policy.Ref{ID: "sim", Version: "v1"},
		json.RawMessage(`{
			"installments":[
				{"month_offset":1,"day_of_month":5,"share_bps":5000},
				{"month_offset":2,"day_of_month":5,"share_bps":5000}
			],
			"business_day_adjustment":"none"
		}`),
	)
	require.NoError(t, err)

	loc, err := time.LoadLocation("Asia/Tehran")
	require.NoError(t, err)

	eval, err := p.Evaluate(time.Date(2025, time.November, 6, 15, 30, 0, 0, loc))
	require.NoError(t, err)
	require.Len(t, eval.Items, 2)

	parts, err := model.AllocateByShareBPS(101, []model.RateBPS{eval.Items[0].ShareBPS, eval.Items[1].ShareBPS})
	require.NoError(t, err)
	require.Equal(t, []uint64{50, 51}, parts)
}

func TestFamily_Validate(t *testing.T) {
	t.Parallel()

	f := merchantsettlement.Family()
	require.Equal(t, merchantsettlement.FamilyCode, f.Code)
	require.NoError(t, f.Validate(json.RawMessage(`{
		"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],
		"business_day_adjustment":"none"
	}`)))
}
