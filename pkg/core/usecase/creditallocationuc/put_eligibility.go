package creditallocationuc

import (
	"context"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PutEligibility registers a person or changes/removes their group. It has a
// separate operation identity from a one-row batch import.
func (uc *UseCase) PutEligibility(ctx context.Context, commandID uuid.UUID, row EligibilityInput, actor string) ([]model.CreditEligibilityEntry, error) {
	return uc.importEligibility(
		ctx,
		commandID,
		"credit.eligibility.put",
		[]EligibilityInput{row},
		actor,
	)
}
