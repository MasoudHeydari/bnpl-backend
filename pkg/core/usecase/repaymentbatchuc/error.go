package repaymentbatchuc

import (
	"errors"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

// businessPartnerPayerNotSupportedError preserves the client-safe payer error and original cause.
func businessPartnerPayerNotSupportedError(cause error) error {
	return cerr.NewPublic(cerr.CodeInvalidArgument, "error.business_partner_payer_not_supported", cause, cerr.Details{Fields: []string{"payer"}})
}

// The provider received BNPL-generated financial input. A provider refusal is
// not a validation error attributed to the customer or a reason to log out.
func prepareReviewError() error {
	return cerr.ServiceUnavailable(errors.New("collection preparation requires operational review"))
}
