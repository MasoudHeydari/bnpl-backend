package model

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestFinancingPlanExamplesValidateWithoutHardcodedActivation(t *testing.T) {
	t.Parallel()

	examples := []struct {
		name    string
		kind    CreditKind
		count   int
		initial bool
		first   FinancingDueKind
		last    FinancingScheduleEntry
	}{
		{
			name:  "monthly single payment",
			kind:  PayNextMonthCreditKind,
			count: 1,
			first: NextJalaliMonthStartFinancingDue,
			last:  FinancingScheduleEntry{Sequence: 1, DueKind: NextJalaliMonthStartFinancingDue},
		},
		{
			name:  "3 no upfront",
			kind:  PayInInstallmentsCreditKind,
			count: 3,
			first: MonthsAfterPurchaseFinancingDue,
			last:  FinancingScheduleEntry{Sequence: 3, DueKind: MonthsAfterPurchaseFinancingDue, Months: 3},
		},
		{
			name:    "4 with first at purchase",
			kind:    PayInInstallmentsCreditKind,
			count:   4,
			initial: true,
			first:   AtPurchaseFinancingDue,
			last:    FinancingScheduleEntry{Sequence: 4, DueKind: MonthsAfterPurchaseFinancingDue, Months: 3},
		},
		{
			name:  "5 no upfront",
			kind:  PayInInstallmentsCreditKind,
			count: 5,
			first: MonthsAfterPurchaseFinancingDue,
			last:  FinancingScheduleEntry{Sequence: 5, DueKind: MonthsAfterPurchaseFinancingDue, Months: 5},
		},
		{
			name:    "5 with upfront",
			kind:    PayInInstallmentsCreditKind,
			count:   5,
			initial: true,
			first:   AtPurchaseFinancingDue,
			last:    FinancingScheduleEntry{Sequence: 5, DueKind: MonthsAfterPurchaseFinancingDue, Months: 4},
		},
	}

	for _, tc := range examples {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			schedule, err := DefaultFinancingSchedule(tc.kind, tc.count, tc.initial)
			require.NoError(t, err)
			require.Len(t, schedule.Installments, tc.count)
			require.Equal(t, tc.first, schedule.Installments[0].DueKind)
			require.Equal(t, tc.last, schedule.Installments[tc.count-1])
			require.NoError(t, ValidateFinancingPlanTerms(tc.kind, tc.count, tc.initial, schedule))
		})
	}
}

func TestValidateFinancingPlanTermsRejectsInconsistentTerms(t *testing.T) {
	t.Parallel()

	four, err := DefaultFinancingSchedule(PayInInstallmentsCreditKind, 4, false)
	require.NoError(t, err)

	fourUpfront, err := DefaultFinancingSchedule(PayInInstallmentsCreditKind, 4, true)
	require.NoError(t, err)

	tests := []struct {
		name     string
		kind     CreditKind
		count    int
		initial  bool
		schedule FinancingSchedule
	}{
		{"unregistered kind", CreditKind("pay_later"), 4, false, four},
		{"count 1 is not installment credit", PayInInstallmentsCreditKind, 1, false, FinancingSchedule{Installments: four.Installments[:1]}},
		{"count above the maximum", PayInInstallmentsCreditKind, 13, false, four},
		{"schedule length mismatch", PayInInstallmentsCreditKind, 3, false, four},
		{"initial flag without upfront entry", PayInInstallmentsCreditKind, 4, true, four},
		{"upfront entry without initial flag", PayInInstallmentsCreditKind, 4, false, fourUpfront},
		{"monthly count with installment kind", PayNextMonthCreditKind, 4, false, four},
		{
			"months must increase",
			PayInInstallmentsCreditKind,
			3,
			false,
			FinancingSchedule{Installments: []FinancingScheduleEntry{
				{Sequence: 1, DueKind: MonthsAfterPurchaseFinancingDue, Months: 2},
				{Sequence: 2, DueKind: MonthsAfterPurchaseFinancingDue, Months: 2},
				{Sequence: 3, DueKind: MonthsAfterPurchaseFinancingDue, Months: 3},
			}},
		},
		{
			"unknown due kind",
			PayInInstallmentsCreditKind,
			3,
			false,
			FinancingSchedule{Installments: []FinancingScheduleEntry{
				{Sequence: 1, DueKind: "whenever"},
				{Sequence: 2, DueKind: MonthsAfterPurchaseFinancingDue, Months: 2},
				{Sequence: 3, DueKind: MonthsAfterPurchaseFinancingDue, Months: 3},
			}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := ValidateFinancingPlanTerms(tc.kind, tc.count, tc.initial, tc.schedule)
			require.ErrorIs(t, err, ErrInvalidFinancingPlan)
		})
	}
}

func TestParseFinancingScheduleIsStrict(t *testing.T) {
	t.Parallel()

	schedule, err := DefaultFinancingSchedule(PayInInstallmentsCreditKind, 3, false)
	require.NoError(t, err)

	raw, err := json.Marshal(schedule)
	require.NoError(t, err)

	parsed, err := ParseFinancingSchedule(raw)
	require.NoError(t, err)
	require.Equal(t, schedule, parsed)

	_, err = ParseFinancingSchedule(json.RawMessage(`{"installments":[],"extra":1}`))
	require.ErrorIs(t, err, ErrInvalidFinancingPlan)

	_, err = ParseFinancingSchedule(json.RawMessage(`{"installments":[]} {}`))
	require.ErrorIs(t, err, ErrInvalidFinancingPlan)
}

func TestFinancingPlanVersionPublishIsImmutable(t *testing.T) {
	t.Parallel()

	actor := SubjectID(uuid.New())
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	draft := FinancingPlanVersion{
		ID:               FinancingPlanVersionID(uuid.New()),
		PlanID:           FinancingPlanID(uuid.New()),
		Version:          1,
		InstallmentCount: 4,
	}
	require.False(t, draft.IsPublished())

	published, err := draft.Publish(actor, now)
	require.NoError(t, err)
	require.True(t, published.IsPublished())
	require.Equal(t, now, *published.PublishedAt)
	require.Equal(t, actor, *published.PublishedBy)
	require.False(t, draft.IsPublished(), "publishing must not mutate the draft value")

	_, err = published.Publish(SubjectID(uuid.New()), now.Add(time.Hour))
	require.ErrorIs(t, err, ErrFinancingPlanVersionImmutable)

	_, err = draft.Publish(SubjectID{}, now)
	require.ErrorIs(t, err, ErrInvalidFinancingPlan)
}

func TestFinancingPlanActivateVersion(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	actor := SubjectID(uuid.New())

	plan := FinancingPlan{
		ID:         FinancingPlanID(uuid.New()),
		Code:       "pay_in_4",
		CreditKind: PayInInstallmentsCreditKind,
		Status:     DraftFinancingPlanStatus,
	}

	draftVersion := FinancingPlanVersion{PlanID: plan.ID, Version: 1}

	_, err := plan.ActivateVersion(draftVersion, now)
	require.ErrorIs(t, err, ErrFinancingPlanVersionNotPublished)

	published, err := draftVersion.Publish(actor, now)
	require.NoError(t, err)

	active, err := plan.ActivateVersion(published, now)
	require.NoError(t, err)
	require.Equal(t, ActiveFinancingPlanStatus, active.Status)
	require.Equal(t, 1, active.CurrentVersion)
	require.Equal(t, now, active.UpdatedAt)

	again, err := active.ActivateVersion(published, now.Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, active, again, "re-activating the current version is a no-op")

	other := published
	other.PlanID = FinancingPlanID(uuid.New())

	_, err = plan.ActivateVersion(other, now)
	require.ErrorIs(t, err, ErrInvalidFinancingPlan)

	retired := active.Retire(now.Add(time.Hour))
	require.Equal(t, RetiredFinancingPlanStatus, retired.Status)
	require.Equal(t, 1, retired.CurrentVersion)
	require.Equal(t, retired, retired.Retire(now.Add(2*time.Hour)))

	_, err = retired.ActivateVersion(published, now)
	require.ErrorIs(t, err, ErrFinancingPlanRetired)
}

func TestFinancingPlanActivateVersionRequiresEnabledCreditKind(t *testing.T) {
	t.Parallel()

	const kind = CreditKind("financing_plan_test_disabled")

	require.NoError(t, RegisterCreditKind(CreditKindDefinition{
		Code:                     kind,
		DisplayName:              "Disabled test kind",
		Enabled:                  false,
		RequiresEvaluatorVersion: true,
	}))

	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	plan := FinancingPlan{ID: FinancingPlanID(uuid.New()), CreditKind: kind, Status: DraftFinancingPlanStatus}

	version, err := FinancingPlanVersion{PlanID: plan.ID, Version: 1}.Publish(SubjectID(uuid.New()), now)
	require.NoError(t, err)

	_, err = plan.ActivateVersion(version, now)
	require.ErrorIs(t, err, ErrFinancingPlanCreditKindDisabled)
}

func TestFinancingPlanIDRoundTrip(t *testing.T) {
	t.Parallel()

	id := FinancingPlanID(uuid.New())

	parsed, err := ParseFinancingPlanID(id.String())
	require.NoError(t, err)
	require.Equal(t, id, parsed)
	require.False(t, parsed.IsZero())
	require.True(t, FinancingPlanID{}.IsZero())

	_, err = ParseFinancingPlanID("not-a-uuid")
	require.Error(t, err)

	var scanned FinancingPlanVersionID

	versionID := FinancingPlanVersionID(uuid.New())
	value, err := versionID.Value()
	require.NoError(t, err)
	require.NoError(t, scanned.Scan(value))
	require.Equal(t, versionID, scanned)
}

func TestValidateFinancingPlanCodeAndName(t *testing.T) {
	t.Parallel()

	require.NoError(t, ValidateFinancingPlanCode("pay_in_4_upfront"))
	require.True(t, errors.Is(ValidateFinancingPlanCode("Pay-In-4"), ErrInvalidFinancingPlan))
	require.True(t, errors.Is(ValidateFinancingPlanCode(""), ErrInvalidFinancingPlan))
	require.NoError(t, ValidateFinancingPlanName("پرداخت در ۴ قسط"))
	require.True(t, errors.Is(ValidateFinancingPlanName("   "), ErrInvalidFinancingPlan))
}

func TestValidateFinancingPlanTermsAllowsBoundedInstallmentSchedules(t *testing.T) {
	t.Parallel()

	for _, count := range []int{2, 6, 12} {
		schedule, err := DefaultFinancingSchedule(PayInInstallmentsCreditKind, count, true)
		require.NoError(t, err)
		require.NoError(t, ValidateFinancingPlanTerms(PayInInstallmentsCreditKind, count, true, schedule))
	}
}
