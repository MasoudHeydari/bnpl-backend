package businesspartneruc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// AssertCapacity verifies the partner's guarantee can cover additionalMinor
// more minor units. A zero amount checks that a guarantee exists and is not
// already over-committed.
func (uc *UseCase) AssertCapacity(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	additionalMinor uint64,
) (model.GuaranteeCapacity, error) {
	const op = "businesspartneruc.UseCase.AssertCapacity"

	if businessPartnerID.IsZero() {
		return model.GuaranteeCapacity{}, fmt.Errorf("%s: business partner id is required", op)
	}

	capacity, err := uc.guarantee.AssertCapacity(ctx, businessPartnerID, additionalMinor)
	if err != nil {
		return model.GuaranteeCapacity{}, fmt.Errorf("%s: assert capacity: %w", op, err)
	}

	return capacity, nil
}
