package financialcorepaymentresultuc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// validateCheckoutAttemptObservation prevents the legacy terminal-intent path
// from applying a result to a different technical attempt. Receipt-first
// accounting requires a stable-debt application path, not rewriting this
// selected attempt's historical status; that evidence is handled separately.
func validateCheckoutAttemptObservation(attempt model.PaymentAttempt, status extcheckoutpayment.GetPaymentStatusResult) error {
	const op = "financialcorepaymentresultuc.validateCheckoutAttemptObservation"

	if status.PaymentAttemptID != nil && attempt.FinancialPaymentAttemptID != nil &&
		*status.PaymentAttemptID != *attempt.FinancialPaymentAttemptID {
		return cerr.Conflict(fmt.Errorf("%s: Financial Core returned a different selected attempt", op))
	}

	if status.ReceiptFirstAccounting != nil {
		// The primary accounting receipt can belong to another attempt. Until
		// the receipt-specific application resolves its exact lineage, retain
		// the debt and reconcile; never interpret a historical intent status
		// as a terminal economic outcome of this selected attempt.
		return fmt.Errorf("%s: %w (receipt-first accounting evidence)", op, ErrPaymentStillInFlight)
	}

	if status.SuccessfulAttemptID != nil {
		if attempt.FinancialPaymentAttemptID == nil ||
			*status.SuccessfulAttemptID != *attempt.FinancialPaymentAttemptID ||
			status.Status != extcheckoutpayment.SucceededPaymentStatus {
			return fmt.Errorf("%s: %w (successful attempt evidence without matching accounting)", op, ErrPaymentStillInFlight)
		}
	}

	if status.AttemptFinality != nil {
		switch *status.AttemptFinality {
		case extcheckoutpayment.PendingAttemptFinality, extcheckoutpayment.ReconciliationRequiredAttemptFinality:
			return fmt.Errorf("%s: %w (selected attempt outcome unresolved)", op, ErrPaymentStillInFlight)

		case extcheckoutpayment.SucceededRecordedAttemptFinality:
			if status.Status != extcheckoutpayment.SucceededPaymentStatus {
				return fmt.Errorf("%s: %w (provider verification recorded, accounting pending)", op, ErrPaymentStillInFlight)
			}
		}
	}

	if status.AttemptStatus != nil {
		if status.Status == extcheckoutpayment.SucceededPaymentStatus &&
			*status.AttemptStatus != extcheckoutpayment.SucceededAttemptStatus {
			return fmt.Errorf("%s: %w (intent success differs from selected attempt)", op, ErrPaymentStillInFlight)
		}

		if *status.AttemptStatus == extcheckoutpayment.StartedAttemptStatus ||
			(*status.AttemptStatus == extcheckoutpayment.SucceededAttemptStatus && status.Status != extcheckoutpayment.SucceededPaymentStatus) {
			return fmt.Errorf("%s: %w (attempt lifecycle does not establish terminal intent result)", op, ErrPaymentStillInFlight)
		}
	}

	return nil
}
