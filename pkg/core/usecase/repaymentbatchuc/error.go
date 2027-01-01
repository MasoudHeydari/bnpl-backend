package repaymentbatchuc

import (
	"errors"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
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

func terminalAccountedNotificationConflict() error {
	return cerr.Conflict(errors.Join(errTerminalAccountedNotification, commandreceipt.ErrFinancialEvidenceConflict))
}

func terminalAccountedNotificationInvalid(err error) error {
	return cerr.InvalidArgument(errors.Join(errTerminalAccountedNotification, err))
}

// terminalAccountedNotificationOutcome reflects the existing committed Inbox
// disposition. Empty means the event was successfully processed.
func terminalAccountedNotificationOutcome(failureCode string) error {
	if failureCode == "" {
		return nil
	}

	if failureCode == collectionFinancialEvidenceConflictFailureCode {
		return terminalAccountedNotificationConflict()
	}

	return terminalAccountedNotificationInvalid(errors.New("rejected collection notification"))
}
