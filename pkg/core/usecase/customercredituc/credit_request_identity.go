package customercredituc

import (
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type creditRequestIdentityState uint8

const (
	creditRequestIdentityValid creditRequestIdentityState = iota
	creditRequestIdentityMismatch
	creditRequestIdentityEvidenceMissing
	creditRequestIdentityRetry
	creditRequestIdentityInvalidReply
)

func classifyCreditRequestIdentity(
	request model.CreditRequest,
	resolved extcustomer.ResolveBySubjectOutput,
	resolveErr error,
) (creditRequestIdentityState, error) {
	const op = "customercredituc.classifyCreditRequestIdentity"

	if cerr.IsCode(resolveErr, cerr.CodeResourceNotFound) {
		return creditRequestIdentityMismatch, nil
	}

	if errors.Is(resolveErr, extcustomer.ErrInvalidSubjectReference) {
		return creditRequestIdentityInvalidReply, fmt.Errorf("%s: Customer contract error: %w", op, resolveErr)
	}

	if resolveErr != nil {
		return creditRequestIdentityRetry, resolveErr
	}

	switch {
	case resolved.ExternalCustomerID.IsZero(), resolved.Status != extcustomer.ActiveStatus && resolved.Status != extcustomer.SuspendedStatus:
		return invalidCreditRequestIdentityReply(op)

	case resolved.NationalCode == nil:
		return creditRequestIdentityEvidenceMissing, nil

	case resolved.Status != extcustomer.ActiveStatus || !crsNationalCodePattern.MatchString(*resolved.NationalCode):
		return invalidCreditRequestIdentityReply(op)

	case *resolved.NationalCode != request.NationalCode || resolved.ExternalCustomerID != request.ExternalCustomerID:
		return creditRequestIdentityMismatch, nil

	default:
		return creditRequestIdentityValid, nil
	}
}

func invalidCreditRequestIdentityReply(op string) (creditRequestIdentityState, error) {
	return creditRequestIdentityInvalidReply, cerr.InternalError(
		fmt.Errorf("%s: Customer contract error: %w", op, extcustomer.ErrInvalidSubjectReference),
	)
}
