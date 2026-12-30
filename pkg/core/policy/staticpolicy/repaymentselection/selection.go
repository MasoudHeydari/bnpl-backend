package repaymentselection

import (
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	repaymentpriorityv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/repaymentpriority/v1"
)

// RequireAllOverdueInstallments enforces the customer's single-payment
// obligation across BOTH credit products and ALL merchants. A scheduled due
// installment is optional until it becomes contractually overdue.
func RequireAllOverdueInstallments(
	selected map[model.InstallmentID]struct{},
	due []model.Installment,
	at time.Time, businessLocation *time.Location,
) error {
	for _, installment := range due {
		if installment.Status == model.OverdueInstallmentStatus ||
			installment.IsOverdueEligible(at, businessLocation) {
			if _, chosen := selected[installment.ID]; !chosen {
				return cerr.Conflict(fmt.Errorf(
					"repayment must include every overdue installment across all credit products",
				))
			}
		}
	}

	return nil
}

// RequireConsecutiveInstallments prevents skipping an earlier unpaid
// installment in a four-installment contract. Paid installments do not need
// to be selected again. A monthly contract has one installment and passes.
func RequireConsecutiveInstallments(
	selected map[model.InstallmentID]struct{},
	contractInstallments []model.Installment,
) error {
	// Repository ListByContractID guarantees installment_order ascending.
	unselectedEarlier := false
	for _, installment := range contractInstallments {
		if !installment.Status.IsActive() {
			continue
		}

		_, chosen := selected[installment.ID]
		if chosen && unselectedEarlier {
			return cerr.Conflict(fmt.Errorf(
				"repayment cannot skip an earlier unpaid installment",
			))
		}

		if !chosen {
			unselectedEarlier = true
		}
	}

	return nil
}

// RequireSinglePriorityInstallment applies the existing single-payment policy
// to the next payable installment of each active contract. A more junior
// obligation cannot be paid ahead of the selected priority, even in Collection.
func RequireSinglePriorityInstallment(selected map[model.InstallmentID]struct{}, nextPerContract []model.Installment, at time.Time) error {
	if len(selected) != 1 {
		return cerr.InvalidArgument(fmt.Errorf("single repayment requires exactly one installment"))
	}

	candidates := make([]repaymentpriorityv1.Candidate, 0, len(nextPerContract))
	for _, installment := range nextPerContract {
		candidates = append(candidates, repaymentpriorityv1.Candidate{Installment: installment})
	}

	priority := repaymentpriorityv1.New().Select(candidates, at)
	for id := range selected {
		if !priority.IsSelected(id) {
			return cerr.Conflict(fmt.Errorf("installment is not the current priority repayment"))
		}
	}

	return nil
}
