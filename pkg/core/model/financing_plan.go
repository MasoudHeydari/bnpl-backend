package model

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// FinancingPlanID is the internal BNPL primary key for a Financing Plan.
type FinancingPlanID uuid.UUID

// ParseFinancingPlanID parses a FinancingPlanID from its canonical string form.
func ParseFinancingPlanID(value string) (FinancingPlanID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return FinancingPlanID{}, fmt.Errorf("parse financing plan id: %w", err)
	}

	return FinancingPlanID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id FinancingPlanID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical financing plan identifier.
func (id FinancingPlanID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this financing plan identifier is unset.
func (id FinancingPlanID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id FinancingPlanID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *FinancingPlanID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = FinancingPlanID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *FinancingPlanID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = FinancingPlanID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id FinancingPlanID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// FinancingPlanVersionID is the internal BNPL primary key for one version of a
// Financing Plan.
type FinancingPlanVersionID uuid.UUID

// ParseFinancingPlanVersionID parses a FinancingPlanVersionID from its canonical string form.
func ParseFinancingPlanVersionID(value string) (FinancingPlanVersionID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return FinancingPlanVersionID{}, fmt.Errorf("parse financing plan version id: %w", err)
	}

	return FinancingPlanVersionID(id), nil
}

// UUID exposes the underlying UUID for persistence and polymorphic boundaries.
func (id FinancingPlanVersionID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical financing plan version identifier.
func (id FinancingPlanVersionID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether this financing plan version identifier is unset.
func (id FinancingPlanVersionID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText encodes the identifier as canonical UUID text.
func (id FinancingPlanVersionID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText decodes a canonical UUID into this identifier.
func (id *FinancingPlanVersionID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = FinancingPlanVersionID(u)

	return nil
}

// Scan reads this identifier from a database value.
func (id *FinancingPlanVersionID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = FinancingPlanVersionID(u)

	return nil
}

// Value provides a database driver representation of this identifier.
func (id FinancingPlanVersionID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

var (
	// ErrInvalidFinancingPlanStatus is returned when a plan status is unknown.
	ErrInvalidFinancingPlanStatus = errors.New("invalid financing plan status")

	// ErrInvalidFinancingPlan is returned when plan terms violate domain rules.
	ErrInvalidFinancingPlan = errors.New("invalid financing plan")

	// ErrFinancingPlanVersionImmutable is returned when a published version
	// would be changed or published again.
	ErrFinancingPlanVersionImmutable = errors.New("published financing plan version is immutable")

	// ErrFinancingPlanVersionNotPublished is returned when an operation needs a
	// published version.
	ErrFinancingPlanVersionNotPublished = errors.New("financing plan version is not published")

	// ErrFinancingPlanRetired is returned when a retired plan would change.
	ErrFinancingPlanRetired = errors.New("financing plan is retired")

	// ErrFinancingPlanCreditKindDisabled is returned when a plan cannot be
	// activated because its credit kind is not financially enabled.
	ErrFinancingPlanCreditKindDisabled = errors.New("financing plan credit kind is not enabled")
)

// FinancingPlanStatus identifies the lifecycle state of a Financing Plan.
type FinancingPlanStatus string

const (
	// DraftFinancingPlanStatus is a plan that was never activated.
	DraftFinancingPlanStatus FinancingPlanStatus = "draft"

	// ActiveFinancingPlanStatus is a plan with a published current version.
	ActiveFinancingPlanStatus FinancingPlanStatus = "active"

	// RetiredFinancingPlanStatus is a terminal state; the plan stays readable
	// for history but can no longer be changed or activated.
	RetiredFinancingPlanStatus FinancingPlanStatus = "retired"
)

// IsValid reports whether the status is known by the domain.
func (s FinancingPlanStatus) IsValid() bool {
	switch s {
	case DraftFinancingPlanStatus, ActiveFinancingPlanStatus, RetiredFinancingPlanStatus:
		return true

	default:
		return false
	}
}

// String returns the wire/database status value.
func (s FinancingPlanStatus) String() string { return string(s) }

// FinancingPlan is the stable identity of one repayment arrangement offered
// for a credit kind (for example "pay in 4 with first installment at
// purchase").
//
// It is independent from Policy Maker policies: a plan says what the
// repayment arrangement is; Policy Maker decides which customers or scopes
// may use it. Terms live in immutable FinancingPlanVersion rows; CurrentVersion
// selects the version new financing should use (0 until first activation).
type FinancingPlan struct {
	// ID is the internal BNPL primary key.
	ID FinancingPlanID `db:"id" json:"id"`

	// Code is the unique, stable machine code (for example pay_in_4_upfront).
	Code string `db:"code" json:"code"`

	// Name is the human-readable plan name.
	Name string `db:"name" json:"name"`

	// CreditKind is the credit account the plan finances.
	CreditKind CreditKind `db:"credit_kind" json:"credit_kind"`

	// Status is the lifecycle state.
	Status FinancingPlanStatus `db:"status" json:"status"`

	// CurrentVersion is the activated published version number; 0 means none.
	CurrentVersion int `db:"current_version" json:"current_version"`

	// CatalogVisible and CatalogRequestable are independent commercial
	// discovery settings; neither grants permission to originate purchases.
	CatalogVisible     bool `db:"catalog_visible" json:"catalog_visible"`
	CatalogRequestable bool `db:"catalog_requestable" json:"catalog_requestable"`

	// CreatedAt is when the plan was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the plan last changed.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// ActivateVersion returns the plan activated on a published version.
//
// Activating on the already-current version is an idempotent no-op that keeps
// UpdatedAt. A retired plan cannot be activated, and the version must be
// published, belong to this plan, and the plan's credit kind must be
// financially enabled.
func (p FinancingPlan) ActivateVersion(
	version FinancingPlanVersion,
	now time.Time,
) (FinancingPlan, error) {
	const op = "model.FinancingPlan.ActivateVersion"

	if p.Status == RetiredFinancingPlanStatus {
		return FinancingPlan{}, fmt.Errorf("%s: %w", op, ErrFinancingPlanRetired)
	}

	if version.PlanID != p.ID {
		return FinancingPlan{}, fmt.Errorf("%s: %w: version belongs to another plan", op, ErrInvalidFinancingPlan)
	}

	if !version.IsPublished() {
		return FinancingPlan{}, fmt.Errorf("%s: %w", op, ErrFinancingPlanVersionNotPublished)
	}

	if !p.CreditKind.IsEnabled() {
		return FinancingPlan{}, fmt.Errorf("%s: %w: %q", op, ErrFinancingPlanCreditKindDisabled, p.CreditKind)
	}

	if p.Status == ActiveFinancingPlanStatus && p.CurrentVersion == version.Version {
		return p, nil
	}

	p.Status = ActiveFinancingPlanStatus
	p.CurrentVersion = version.Version
	p.UpdatedAt = now

	return p, nil
}

// Retire returns the plan in its terminal retired state. Retiring a retired
// plan is an idempotent no-op.
func (p FinancingPlan) Retire(now time.Time) FinancingPlan {
	if p.Status == RetiredFinancingPlanStatus {
		return p
	}

	p.Status = RetiredFinancingPlanStatus
	p.UpdatedAt = now

	return p
}

// FinancingPlanVersion is one version of a Financing Plan's terms.
//
// A version is created as an unpublished draft and becomes immutable when it is
// published; after that neither its terms nor its publication evidence can
// change.
type FinancingPlanVersion struct {
	// ID is the internal BNPL primary key.
	ID FinancingPlanVersionID `db:"id" json:"id"`

	// PlanID is the owning plan.
	PlanID FinancingPlanID `db:"plan_id" json:"plan_id"`

	// Version is the monotonically increasing version number within the plan.
	Version int `db:"version" json:"version"`

	// InstallmentCount is the total number of installments, including an
	// installment due at purchase.
	InstallmentCount int `db:"installment_count" json:"installment_count"`

	// InitialPaymentRequired reports whether the first installment is due at
	// purchase.
	InitialPaymentRequired bool `db:"initial_payment_required" json:"initial_payment_required"`

	// ScheduleJSON is the canonical JSON encoding of FinancingSchedule.
	ScheduleJSON json.RawMessage `db:"schedule" json:"schedule"`

	// CreatedBy is the administrator who created the version.
	CreatedBy SubjectID `db:"created_by" json:"created_by"`

	// CreatedAt is when the version was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// PublishedAt is when the version became immutable; nil while a draft.
	PublishedAt *time.Time `db:"published_at" json:"published_at,omitempty"`

	// PublishedBy is the administrator who published the version; nil while a draft.
	PublishedBy *SubjectID `db:"published_by" json:"published_by,omitempty"`
}

// FinancingPlanPresentation identifies the exact terms shown to a customer
// without exposing internal plan or version identifiers.
type FinancingPlanPresentation struct {
	Code                   string
	Version                int
	InstallmentCount       int
	InitialPaymentRequired bool
}

// IsPublished reports whether the version is immutable.
func (v FinancingPlanVersion) IsPublished() bool { return v.PublishedAt != nil }

// Schedule decodes ScheduleJSON.
func (v FinancingPlanVersion) Schedule() (FinancingSchedule, error) {
	return ParseFinancingSchedule(v.ScheduleJSON)
}

// Publish returns the version marked as published by actor at now.
//
// It fails with ErrFinancingPlanVersionImmutable when the version is already
// published, so publication evidence can never be overwritten.
func (v FinancingPlanVersion) Publish(
	actor SubjectID,
	now time.Time,
) (FinancingPlanVersion, error) {
	const op = "model.FinancingPlanVersion.Publish"

	if v.IsPublished() {
		return FinancingPlanVersion{}, fmt.Errorf("%s: %w", op, ErrFinancingPlanVersionImmutable)
	}

	if actor.IsZero() {
		return FinancingPlanVersion{}, fmt.Errorf("%s: %w: actor is required", op, ErrInvalidFinancingPlan)
	}

	if now.IsZero() {
		return FinancingPlanVersion{}, fmt.Errorf("%s: %w: publication time is required", op, ErrInvalidFinancingPlan)
	}

	v.PublishedAt = &now
	v.PublishedBy = &actor

	return v, nil
}

// FinancingDueKind identifies when one installment of a plan is due.
type FinancingDueKind string

const (
	// AtPurchaseFinancingDue is due when the purchase is confirmed.
	AtPurchaseFinancingDue FinancingDueKind = "at_purchase"

	// MonthsAfterPurchaseFinancingDue is due a whole number of months after the purchase.
	MonthsAfterPurchaseFinancingDue FinancingDueKind = "months_after_purchase"

	// NextJalaliMonthStartFinancingDue is due on the first of the next Jalali month.
	NextJalaliMonthStartFinancingDue FinancingDueKind = "next_jalali_month_start"
)

// FinancingScheduleEntry describes the due rule of one installment.
type FinancingScheduleEntry struct {
	// Sequence is the 1-based installment number.
	Sequence int `json:"sequence"`

	// DueKind selects the due rule.
	DueKind FinancingDueKind `json:"due_kind"`

	// Months is the month offset; only for MonthsAfterPurchaseFinancingDue.
	Months int `json:"months,omitempty"`
}

// FinancingSchedule is the structured installment schedule of a plan version.
type FinancingSchedule struct {
	// Installments lists one entry per installment in sequence order.
	Installments []FinancingScheduleEntry `json:"installments"`
}

// Validate checks the schedule against the plan terms.
func (s FinancingSchedule) Validate(installmentCount int, initialPaymentRequired bool) error {
	const op = "model.FinancingSchedule.Validate"

	if len(s.Installments) != installmentCount {
		return fmt.Errorf(
			"%s: %w: schedule has %d entries, installment count is %d",
			op,
			ErrInvalidFinancingPlan,
			len(s.Installments),
			installmentCount,
		)
	}

	previousMonths := 0

	for i, entry := range s.Installments {
		if entry.Sequence != i+1 {
			return fmt.Errorf("%s: %w: entry %d has sequence %d", op, ErrInvalidFinancingPlan, i+1, entry.Sequence)
		}

		switch entry.DueKind {
		case AtPurchaseFinancingDue:
			if i != 0 || entry.Months != 0 {
				return fmt.Errorf("%s: %w: at_purchase is only valid for the first installment", op, ErrInvalidFinancingPlan)
			}

		case MonthsAfterPurchaseFinancingDue:
			if entry.Months <= previousMonths {
				return fmt.Errorf("%s: %w: entry %d months must increase", op, ErrInvalidFinancingPlan, entry.Sequence)
			}

			previousMonths = entry.Months

		case NextJalaliMonthStartFinancingDue:
			if installmentCount != 1 || entry.Months != 0 {
				return fmt.Errorf(
					"%s: %w: next_jalali_month_start is only valid for a single installment",
					op,
					ErrInvalidFinancingPlan,
				)
			}

		default:
			return fmt.Errorf("%s: %w: entry %d has unknown due kind %q", op, ErrInvalidFinancingPlan, entry.Sequence, entry.DueKind)
		}
	}

	hasUpfront := len(s.Installments) > 0 && s.Installments[0].DueKind == AtPurchaseFinancingDue
	if hasUpfront != initialPaymentRequired {
		return fmt.Errorf(
			"%s: %w: initial payment flag does not match the first installment",
			op,
			ErrInvalidFinancingPlan,
		)
	}

	return nil
}

// RepaymentTenureMonths reports the latest due time in calendar months for
// an already validated schedule, not the number of installments. A due date
// on the first of the next Jalali month occupies one calendar month.
func (s FinancingSchedule) RepaymentTenureMonths() uint {
	var latest int
	for _, entry := range s.Installments {
		switch entry.DueKind {
		case NextJalaliMonthStartFinancingDue:
			latest = max(latest, 1)

		case MonthsAfterPurchaseFinancingDue:
			latest = max(latest, entry.Months)
		}
	}

	return uint(latest)
}

// ParseFinancingSchedule strictly decodes a JSON schedule. Unknown fields and
// trailing data are rejected.
func ParseFinancingSchedule(raw json.RawMessage) (FinancingSchedule, error) {
	const op = "model.ParseFinancingSchedule"

	var schedule FinancingSchedule

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	err := dec.Decode(&schedule)
	if err != nil {
		return FinancingSchedule{}, fmt.Errorf("%s: %w: %w", op, ErrInvalidFinancingPlan, err)
	}

	if dec.More() {
		return FinancingSchedule{}, fmt.Errorf("%s: %w: trailing data", op, ErrInvalidFinancingPlan)
	}

	return schedule, nil
}

// DefaultFinancingSchedule derives the canonical schedule for plan terms:
// monthly single-payment credit is due on the next Jalali month start;
// otherwise installments fall monthly, starting at purchase when an initial
// payment is required.
func DefaultFinancingSchedule(
	kind CreditKind,
	installmentCount int,
	initialPaymentRequired bool,
) (FinancingSchedule, error) {
	const op = "model.DefaultFinancingSchedule"

	if installmentCount < 1 {
		return FinancingSchedule{}, fmt.Errorf("%s: %w: installment count must be positive", op, ErrInvalidFinancingPlan)
	}

	if kind == PayNextMonthCreditKind {
		if installmentCount != 1 || initialPaymentRequired {
			return FinancingSchedule{}, fmt.Errorf(
				"%s: %w: pay_next_month is a single payment without an initial payment",
				op,
				ErrInvalidFinancingPlan,
			)
		}

		return FinancingSchedule{Installments: []FinancingScheduleEntry{
			{Sequence: 1, DueKind: NextJalaliMonthStartFinancingDue},
		}}, nil
	}

	entries := make([]FinancingScheduleEntry, 0, installmentCount)
	months := 1

	for seq := 1; seq <= installmentCount; seq++ {
		if seq == 1 && initialPaymentRequired {
			entries = append(entries, FinancingScheduleEntry{Sequence: seq, DueKind: AtPurchaseFinancingDue})

			continue
		}

		entries = append(entries, FinancingScheduleEntry{
			Sequence: seq,
			DueKind:  MonthsAfterPurchaseFinancingDue,
			Months:   months,
		})
		months++
	}

	return FinancingSchedule{Installments: entries}, nil
}

// ValidateFinancingPlanTerms checks version terms against the plan credit kind.
//
// The independent products keep their schedule constraints; plan identity
// is not derived from the installment count.
func ValidateFinancingPlanTerms(
	kind CreditKind,
	installmentCount int,
	initialPaymentRequired bool,
	schedule FinancingSchedule,
) error {
	const op = "model.ValidateFinancingPlanTerms"

	if !kind.IsValid() {
		return fmt.Errorf("%s: %w: unregistered credit kind %q", op, ErrInvalidFinancingPlan, kind)
	}

	if installmentCount < 1 || installmentCount > MaxFinancingInstallmentCount {
		return fmt.Errorf(
			"%s: %w: installment count must be between 1 and %d",
			op,
			ErrInvalidFinancingPlan,
			MaxFinancingInstallmentCount,
		)
	}

	if kind == PayInInstallmentsCreditKind && installmentCount < 2 {
		return fmt.Errorf("%s: %w: installment credit requires at least two installments", op, ErrInvalidFinancingPlan)
	}

	if kind == PayNextMonthCreditKind && (installmentCount != 1 || initialPaymentRequired) {
		return fmt.Errorf("%s: %w: monthly credit requires one deferred installment", op, ErrInvalidFinancingPlan)
	}

	err := schedule.Validate(installmentCount, initialPaymentRequired)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	return nil
}

// MaxFinancingInstallmentCount bounds the installment count of one plan version.
const MaxFinancingInstallmentCount = 12

// ValidateFinancingPlanCode checks the stable machine code of a plan.
func ValidateFinancingPlanCode(code string) error {
	const op = "model.ValidateFinancingPlanCode"

	if !creditKindCodePattern.MatchString(code) {
		return fmt.Errorf(
			"%s: %w: code must match ^[a-z][a-z0-9_]{0,63}$",
			op,
			ErrInvalidFinancingPlan,
		)
	}

	return nil
}

// ValidateFinancingPlanName checks the display name of a plan.
func ValidateFinancingPlanName(name string) error {
	const op = "model.ValidateFinancingPlanName"

	trimmed := strings.TrimSpace(name)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > 200 {
		return fmt.Errorf("%s: %w: name must be 1 to 200 characters", op, ErrInvalidFinancingPlan)
	}

	return nil
}
