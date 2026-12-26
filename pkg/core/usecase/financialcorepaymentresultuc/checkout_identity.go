package financialcorepaymentresultuc

import (
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type checkoutPaymentIdentity struct {
	invoice string
	session string
	attempt string
}

func (input ProcessInput) reportedCheckoutIdentity() checkoutPaymentIdentity {
	if input.checkoutReportedIdentity != nil {
		return *input.checkoutReportedIdentity
	}

	return checkoutPaymentIdentity{
		invoice: input.InvoiceID,
		session: input.PaymentSessionID,
		attempt: input.PaymentAttemptID,
	}
}

func (input *ProcessInput) applyCheckoutIdentity(identity checkoutPaymentIdentity) {
	input.InvoiceID = identity.invoice
	input.PaymentSessionID = identity.session
	input.PaymentAttemptID = identity.attempt
}

// resolveCheckoutPaymentIdentity takes missing GetPaymentStatus metadata only
// from local records for the exact Financial Core intent. The event metadata
// can correlate a trusted provider notification, but cannot override a
// persisted value. For a Get-only invocation there is no event metadata.
func resolveCheckoutPaymentIdentity(
	input ProcessInput,
	attempt model.PaymentAttempt,
	contract model.Contract,
) (checkoutPaymentIdentity, error) {
	const op = "financialcorepaymentresultuc.resolveCheckoutPaymentIdentity"

	if contract.ID != attempt.ContractID || input.PaymentIntentID == "" ||
		storedPaymentIdentifier(attempt.FinancialPaymentIntentID) != input.PaymentIntentID {
		return checkoutPaymentIdentity{}, cerr.Conflict(fmt.Errorf("%s: payment intent does not belong to the contract attempt", op))
	}

	reported := input.reportedCheckoutIdentity()
	contractIntent := storedPaymentIdentifier(contract.FinancialPaymentIntentID)
	var contractInvoice, contractSession, contractAttempt *string
	if contractIntent == input.PaymentIntentID {
		contractInvoice = contract.FinancialInvoiceID
		contractSession = contract.FinancialPaymentSessionID
		contractAttempt = contract.FinancialPaymentAttemptID
		if storedPaymentIdentifier(contract.SuccessfulFinancialPaymentAttemptID) != "" {
			contractAttempt = contract.SuccessfulFinancialPaymentAttemptID
		}
	} else if contractIntent != "" &&
		(input.EventType == PaymentStatusRecoveryEventType ||
			input.PaymentStatus == model.FailedFinancialPaymentResultStatus ||
			input.PaymentStatus == model.CanceledFinancialPaymentResultStatus) {
		// A previous or newer checkout attempt can leave a different snapshot
		// on the contract. Do not borrow its identifiers or let a stale terminal
		// result reopen the CheckoutSession for a different payment.
		return checkoutPaymentIdentity{}, cerr.Conflict(fmt.Errorf("%s: stored checkout metadata belongs to another intent", op))
	}

	invoice, invoiceOK := matchingCheckoutIdentifier(reported.invoice, contractInvoice)
	session, sessionOK := matchingCheckoutIdentifier(reported.session, attempt.FinancialPaymentSessionID, contractSession)
	provider, providerOK := matchingCheckoutIdentifier(reported.attempt, attempt.FinancialPaymentAttemptID, contractAttempt)
	if !invoiceOK || !sessionOK || !providerOK {
		return checkoutPaymentIdentity{}, cerr.Conflict(fmt.Errorf("%s: external checkout identity does not match stored references", op))
	}

	return checkoutPaymentIdentity{invoice: invoice, session: session, attempt: provider}, nil
}

func matchingCheckoutIdentifier(reported string, stored ...*string) (string, bool) {
	matched := strings.TrimSpace(reported)
	for _, id := range stored {
		value := storedPaymentIdentifier(id)
		if value == "" {
			continue
		}

		if matched != "" && value != matched {
			return "", false
		}

		matched = value
	}

	return matched, true
}

func storedPaymentIdentifier(value *string) string {
	if value == nil {
		return ""
	}

	return strings.TrimSpace(*value)
}
