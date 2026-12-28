package repaymentbatchuc

import "github.com/parstis/bnpl-backend/pkg/core/cerr"

// businessPartnerPayerNotSupportedError preserves the client-safe payer error and original cause.
func businessPartnerPayerNotSupportedError(cause error) error {
	return cerr.NewPublic(cerr.CodeInvalidArgument, "error.business_partner_payer_not_supported", cause, cerr.Details{Fields: []string{"payer"}})
}
