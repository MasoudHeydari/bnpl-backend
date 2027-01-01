package customercredituc

import (
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// AllCreditStatus summarizes independent product assignments. Limits and
// available amounts must NEVER be added across products: monthly credit cannot
// finance a pay-in-four checkout or vice versa.
type AllCreditStatus string

const (
	AllCreditNotAssigned       AllCreditStatus = "not_assigned"
	AllCreditPartiallyAssigned AllCreditStatus = "partially_assigned"
	AllCreditAssigned          AllCreditStatus = "assigned"
)

func offeredCreditKinds() []model.CreditKind {
	definitions := model.RegisteredCreditKinds()
	kinds := make([]model.CreditKind, 0, len(definitions))
	for _, def := range definitions {
		if def.Enabled {
			kinds = append(kinds, def.Code)
		}
	}

	return kinds
}

// AggregateCreditStatus returns the overall state without treating the two
// limits as one fungible balance. Expired products remain visible and require
// reassessment, not silent omission.
func AggregateCreditStatus(credits []Output) AllCreditStatus {
	var active, assigned int
	for _, item := range credits {
		if item.Status == SummaryStatusActive {
			active++
		}

		if item.Status != SummaryStatusNotAssigned {
			assigned++
		}
	}

	if active > 0 && active == len(credits) {
		return AllCreditAssigned
	}

	if assigned == 0 {
		return AllCreditNotAssigned
	}

	return AllCreditPartiallyAssigned
}

// CreditAssignment keeps the kind of each independent assignment explicit.
type CreditAssignment struct {
	CreditKind model.CreditKind
	Assignment AssignInitialLimitOutput
}
