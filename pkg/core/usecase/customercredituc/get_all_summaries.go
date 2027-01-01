package customercredituc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// AllSummariesOutput always includes every supported credit product,
// including products that have not yet been assigned.
type AllSummariesOutput struct {
	Status     AllCreditStatus
	CustomerID model.CustomerID
	Credits    []Output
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
