package customercredituc

import (
	"context"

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

// AllSummariesOutput always includes every supported credit product,
// including products that have not yet been assigned.
type AllSummariesOutput struct {
	Status     AllCreditStatus
	CustomerID model.CustomerID
	Credits    []Output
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

// GetAllSummaries resolves the authenticated customer once and reads both
// accounts in one local transaction. CreditUsage is determined by the same
// collections restriction evaluation for both products. Neither account
// inherits exposure, policy, or availability from the other.
func (uc *UseCase) GetAllSummaries(ctx context.Context, input Input) (AllSummariesOutput, error) {
	out, err := uc.readSummaries(ctx, input, offeredCreditKinds())
	if err != nil {
		return AllSummariesOutput{}, err
	}

	out.Status = AggregateCreditStatus(out.Credits)
	return out, nil
}

// AllAssignmentsOutput describes the two independently persisted assessment
// results. Each credit product has its own immutable Decision and journal.
type AllAssignmentsOutput struct {
	Status  AllCreditStatus
	Credits []CreditAssignment
}

// CreditAssignment keeps the kind of each independent assignment explicit.
type CreditAssignment struct {
	CreditKind model.CreditKind
	Assignment AssignInitialLimitOutput
}

// InitiateAll assigns each product in turn, idempotently. This is a durable
// two-step application workflow, NOT an all-or-nothing financial transaction.
// If the second assessment fails, the first assignment remains valid; retrying
// the same request safely resumes the missing assessment.
func (uc *UseCase) InitiateAll(ctx context.Context, input AssignInitialLimitInput) (AllAssignmentsOutput, error) {
	kinds := offeredCreditKinds()
	output := AllAssignmentsOutput{Credits: make([]CreditAssignment, 0, len(kinds))}
	if len(kinds) == 0 {
		output.Status = AllCreditNotAssigned

		return output, nil
	}

	identity, err := uc.resolveActiveExternalCustomerIdentity(ctx, input.SubjectID.AsExternalSubjectID())
	if err != nil {
		return AllAssignmentsOutput{}, err
	}

	var active, assigned int
	for _, kind := range kinds {
		productInput := input
		productInput.CreditKind = kind
		assignment, err := uc.submitResolvedCreditRequest(ctx, productInput, kind, identity)
		if err != nil {
			return AllAssignmentsOutput{}, err
		}

		output.Credits = append(output.Credits, CreditAssignment{
			CreditKind: kind,
			Assignment: assignment,
		})
		if assignment.Result == AssignInitialLimitResultCreated ||
			assignment.Result == AssignInitialLimitResultAlreadyAssigned {
			active++
			assigned++
		}
	}
	switch {
	case active > 0 && active == len(kinds):
		output.Status = AllCreditAssigned

	case assigned == 0:
		output.Status = AllCreditNotAssigned
	default:
		output.Status = AllCreditPartiallyAssigned
	}
	return output, nil
}
