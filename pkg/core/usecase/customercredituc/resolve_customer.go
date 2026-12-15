package customercredituc

import (
	"context"
	"fmt"
	"regexp"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// resolveActiveExternalCustomerIdentity takes the trusted Subject and resolves it
// through Customer Reference Service outside any DB transaction, and returns
// the CRS customer_id only when status is ACTIVE.
//
// That stable CRS id is persisted as customer_profiles.external_customer_id.
// The legal-person national code determines the CreditOwner policy scope.
type resolvedCustomerIdentity struct {
	ExternalCustomerID model.ExternalCustomerID
	NationalCode       string
}

var crsNationalCodePattern = regexp.MustCompile(`^[0-9]{10}$`)

func (uc *UseCase) resolveActiveExternalCustomerIdentity(
	ctx context.Context,
	subjectID model.ExternalSubjectID,
) (resolvedCustomerIdentity, error) {
	const op = "customercredituc.UseCase.resolveActiveExternalCustomerIdentity"

	resolved, err := uc.customerResolver.ResolveBySubject(
		ctx,
		extcustomer.ResolveBySubjectInput{SubjectID: subjectID},
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return resolvedCustomerIdentity{}, customerReferenceNotFoundError(err)
		}

		return resolvedCustomerIdentity{}, fmt.Errorf("%s: resolve customer by subject: %w", op, err)
	}

	if resolved.ExternalCustomerID.IsZero() {
		return resolvedCustomerIdentity{}, cerr.InternalError(
			fmt.Errorf("%s: customer reference service returned an empty customer id", op),
		)
	}

	switch resolved.Status {
	case extcustomer.ActiveStatus:
		uc.observer.CustomerResolved(ctx, resolved.ExternalCustomerID)

		if resolved.NationalCode == nil {
			return resolvedCustomerIdentity{}, customerIdentityEvidenceRequiredError()
		}

		if !crsNationalCodePattern.MatchString(*resolved.NationalCode) {
			return resolvedCustomerIdentity{}, cerr.InternalError(fmt.Errorf("%s: Customer Reference Service returned an invalid national code", op))
		}
		return resolvedCustomerIdentity{ExternalCustomerID: resolved.ExternalCustomerID, NationalCode: *resolved.NationalCode}, nil

	case extcustomer.SuspendedStatus:
		return resolvedCustomerIdentity{}, customerReferenceNotActiveError(
			fmt.Errorf("%s: customer reference status is suspended", op),
		)

	default:
		return resolvedCustomerIdentity{}, cerr.InternalError(
			fmt.Errorf("%s: unsupported customer reference status %q", op, resolved.Status),
		)
	}
}
