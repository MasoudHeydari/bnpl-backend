package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ExternalCustomerIDForSubject resolves the CRS external_customer_id for an
// authenticated Identity subject. Payment-link JWT routes use this after create
// so subsequent steps do not re-bind phone OTP state.
func (uc *UseCase) ExternalCustomerIDForSubject(
	ctx context.Context,
	externalSubjectID model.ExternalSubjectID,
) (model.ExternalCustomerID, error) {
	const op = "checkoutsessionuc.UseCase.ExternalCustomerIDForSubject"

	if externalSubjectID.IsZero() {
		return model.ExternalCustomerID{}, externalCustomerIDRequiredError()
	}

	var externalCustomerID model.ExternalCustomerID

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		customerQ := uc.customerProfile.Conn(conn)
		profile, err := customerQ.GetByExternalSubjectID(ctx, externalSubjectID)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return checkoutCustomerIdentityConflictError(fmt.Errorf(
					"%s: customer profile not found for subject",
					op,
				))
			}

			return err
		}

		if profile.ExternalCustomerID.IsZero() {
			return cerr.InternalError(fmt.Errorf("%s: profile missing external customer id", op))
		}

		externalCustomerID = profile.ExternalCustomerID

		return nil
	})
	if err != nil {
		return model.ExternalCustomerID{}, err
	}

	return externalCustomerID, nil
}
