package creditallocationuc

import (
	"context"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ImportEligibility is an atomic, bounded administrative import. Validation
// and all identity conflicts are checked before the transaction commits.
// JSON decoding belongs to the transport adapter; the core accepts typed rows.
func (uc *UseCase) ImportEligibility(ctx context.Context, commandID uuid.UUID, rows []EligibilityInput, actor string) ([]model.CreditEligibilityEntry, error) {
	return uc.importEligibility(
		ctx,
		commandID,
		"credit.eligibility.import",
		rows,
		actor,
	)
}
