package customercredituc

import (
	"context"
)

// AllAssignmentsOutput describes the two independently persisted assessment
// results. Each credit product has its own immutable Decision and journal.
type AllAssignmentsOutput struct {
	Status  AllCreditStatus
	Credits []CreditAssignment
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
