package businesspartneruc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// EnsureActiveGuarantee verifies the business partner has an active guarantee.
//
// Organizational credit activation must call this before activating credit and
// must stop on any error. It performs no database access.
func (uc *UseCase) EnsureActiveGuarantee(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
) error {
	const op = "businesspartneruc.UseCase.EnsureActiveGuarantee"

	if businessPartnerID.IsZero() {
		return fmt.Errorf("%s: business partner id is required", op)
	}

	err := uc.guarantee.EnsureActiveGuarantee(ctx, businessPartnerID)
	if err != nil {
		return fmt.Errorf("%s: validate guarantee: %w", op, err)
	}

	return nil
}
