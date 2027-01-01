package repaymentselection

import (
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// BusinessDueDate is the contractual due day, independent of UTC timestamp
// order and product/contract identity.
func BusinessDueDate(dueAt time.Time, businessLocation *time.Location) time.Time {
	year, month, day := dueAt.In(businessLocation).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, businessLocation)
}

// EarliestOutstandingDueDate returns the first unpaid business day. A
// missing due date is invalid debt evidence rather than a reason to skip it.
func EarliestOutstandingDueDate(outstanding []model.Installment, businessLocation *time.Location) (time.Time, error) {
	if businessLocation == nil {
		return time.Time{}, cerr.InternalError(fmt.Errorf("repayment business location is required"))
	}
	var earliest time.Time
	for _, installment := range outstanding {
		if !installment.Status.IsActive() {
			continue
		}
		if installment.DueAt.IsZero() {
			return time.Time{}, cerr.Conflict(fmt.Errorf("outstanding installment has no valid due date"))
		}
		due := BusinessDueDate(installment.DueAt, businessLocation)
		if earliest.IsZero() || due.Before(earliest) {
			earliest = due
		}
	}
	return earliest, nil
}

// RequireChronologicalInstallments enforces the same customer-wide rule for
// every selection size. All unpaid debt strictly earlier than the latest
// selected business day must be included. Unselected same-day debt is allowed.
// Callers must provide the entire outstanding customer debt, including debt
// with unresolved payment, cancellation, or adjustment evidence.
func RequireChronologicalInstallments(
	selected map[model.InstallmentID]struct{},
	outstanding []model.Installment,
	businessLocation *time.Location,
) error {
	if len(selected) == 0 {
		return cerr.InvalidArgument(fmt.Errorf("empty repayment selection"))
	}
	if businessLocation == nil {
		return cerr.InternalError(fmt.Errorf("repayment business location is required"))
	}

	var latest time.Time
	found := make(map[model.InstallmentID]struct{}, len(selected))
	for _, installment := range outstanding {
		if !installment.Status.IsActive() {
			continue
		}
		if installment.DueAt.IsZero() {
			return cerr.Conflict(fmt.Errorf("outstanding installment has no valid due date"))
		}
		if _, chosen := selected[installment.ID]; chosen {
			due := BusinessDueDate(installment.DueAt, businessLocation)
			if latest.IsZero() || due.After(latest) {
				latest = due
			}
			found[installment.ID] = struct{}{}
		}
	}
	if len(found) != len(selected) {
		return cerr.Conflict(fmt.Errorf("selection includes a non-outstanding installment"))
	}

	for _, installment := range outstanding {
		if !installment.Status.IsActive() {
			continue
		}
		if _, chosen := selected[installment.ID]; chosen {
			continue
		}
		if BusinessDueDate(installment.DueAt, businessLocation).Before(latest) {
			return cerr.Conflict(fmt.Errorf("repayment must include all earlier unpaid installment dates"))
		}
	}
	return nil
}
