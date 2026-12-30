package model

import (
	"strings"
	"time"
)

// ContractHasFinancialCheckoutPaymentSession reports whether the Contract
// carries a complete Financial Core checkout payment-session snapshot.
//
// Completeness requires a nonempty PaymentIntent ID, PaymentSession ID,
// customer payment URL, and a session expiry. It does not judge whether the
// session is still usable at a wall-clock instant.
func ContractHasFinancialCheckoutPaymentSession(contractRow Contract) bool {
	return contractRow.FinancialPaymentIntentID != nil &&
		strings.TrimSpace(*contractRow.FinancialPaymentIntentID) != "" &&
		contractRow.FinancialPaymentSessionID != nil &&
		strings.TrimSpace(*contractRow.FinancialPaymentSessionID) != "" &&
		contractRow.FinancialPaymentLink != nil &&
		strings.TrimSpace(*contractRow.FinancialPaymentLink) != "" &&
		contractRow.FinancialPaymentExpiresAt != nil &&
		!contractRow.FinancialPaymentExpiresAt.IsZero()
}

// PaymentAttemptHasFinancialCheckoutSession reports whether the PaymentAttempt
// carries a complete Financial Core checkout payment-session snapshot.
func PaymentAttemptHasFinancialCheckoutSession(attempt PaymentAttempt) bool {
	return attempt.FinancialPaymentIntentID != nil &&
		strings.TrimSpace(*attempt.FinancialPaymentIntentID) != "" &&
		attempt.FinancialPaymentSessionID != nil &&
		strings.TrimSpace(*attempt.FinancialPaymentSessionID) != "" &&
		attempt.PaymentURL != nil &&
		strings.TrimSpace(*attempt.PaymentURL) != "" &&
		attempt.FinancialPaymentExpiresAt != nil &&
		!attempt.FinancialPaymentExpiresAt.IsZero()
}

// CheckoutContractSessionMatchesAttempt reports whether Contract and
// PaymentAttempt agree on the Financial Core checkout payment-session identity.
//
// Agreement requires both sides to be complete and to share the same
// PaymentIntent ID, PaymentSession ID, customer payment URL, and expiry.
// PaymentURL / FinancialPaymentLink is immutable for one PaymentSession; a
// mismatched link is identity disagreement, not a refresh. When both sides
// also store a Financial PaymentAttempt ID, those must agree.
func CheckoutContractSessionMatchesAttempt(contractRow Contract, attempt PaymentAttempt) bool {
	if !ContractHasFinancialCheckoutPaymentSession(contractRow) ||
		!PaymentAttemptHasFinancialCheckoutSession(attempt) {
		return false
	}

	if *contractRow.FinancialPaymentIntentID != *attempt.FinancialPaymentIntentID ||
		*contractRow.FinancialPaymentSessionID != *attempt.FinancialPaymentSessionID ||
		*contractRow.FinancialPaymentLink != *attempt.PaymentURL ||
		!contractRow.FinancialPaymentExpiresAt.Equal(*attempt.FinancialPaymentExpiresAt) {
		return false
	}

	if contractRow.FinancialPaymentAttemptID != nil && attempt.FinancialPaymentAttemptID != nil &&
		*contractRow.FinancialPaymentAttemptID != *attempt.FinancialPaymentAttemptID {
		return false
	}

	return true
}

// CheckoutPaymentSessionUsableAt reports whether a matched Contract/Attempt
// payment session may still be presented for ordinary customer payment
// continuation at now.
//
// Usability requires identity agreement and that now is strictly before the
// BNPL EffectivePaymentDeadline (earlier of Contract.ExpiresAt and the FC
// PaymentSession expiry when present). An FC link that outlives the BNPL
// contract deadline is not customer-actionable.
func CheckoutPaymentSessionUsableAt(contractRow Contract, attempt PaymentAttempt, now time.Time) bool {
	if attempt.ClosedBySepAdmissionCommandID != nil || attempt.FinancialPositiveObservedAt != nil || attempt.FinancialAccountingReceiptID != nil || !CheckoutContractSessionMatchesAttempt(contractRow, attempt) {
		return false
	}

	return contractRow.EffectivePaymentDeadline().After(now.UTC())
}

// AllowsCheckoutPaymentInitiationAt reports whether BNPL may start or resume
// an ordinary customer checkout payment at now. Incomplete FC session metadata
// does not bypass Contract.ExpiresAt: EffectivePaymentDeadline falls back to
// the contract deadline when FinancialPaymentExpiresAt is absent.
func (c Contract) AllowsCheckoutPaymentInitiationAt(now time.Time) bool {
	if !c.Status.AllowsCustomerPaymentContinuation() {
		return false
	}

	return c.EffectivePaymentDeadline().After(now.UTC())
}

// AllowsCheckoutSEPAdmissionAt is the local commercial deadline for an
// explicit, consent-bound request to Financial Core. Expiry of the previous
// bank session ends its customer action, not the original Contract lifetime.
// This is NOT an admission, payment authorization, grant extension, or
// permission to reopen an old link. All FC and local evidence fences remain.
func (c Contract) AllowsCheckoutSEPAdmissionAt(now time.Time) bool {
	return c.Status.AllowsCustomerPaymentContinuation() && c.ExpiresAt.After(now.UTC())
}

// CheckoutSEPPredecessorHasUnresolvedEvidence permits requesting authoritative
// admission only for a known checkout payment with no local positive or integrity
// conflict. It never establishes FC retry eligibility or bank finality.
func CheckoutSEPPredecessorHasUnresolvedEvidence(attempt PaymentAttempt) bool {
	if attempt.Purpose != CheckoutFirstInstallmentFinancialCorePaymentPurpose || attempt.FinancialOutcomeResolved ||
		attempt.FinancialPositiveObservedAt != nil || attempt.FinancialPaidAt != nil || attempt.AppliedAt != nil || attempt.FinancialPaymentIntentID == nil ||
		strings.TrimSpace(*attempt.FinancialPaymentIntentID) == "" || attempt.FinancialPaymentAttemptID == nil ||
		strings.TrimSpace(*attempt.FinancialPaymentAttemptID) == "" || attempt.FinancialCollectionObligationID == nil ||
		strings.TrimSpace(*attempt.FinancialCollectionObligationID) == "" {
		return false
	}

	if attempt.State == ReconciliationRequiredPaymentAttemptState && attempt.ReconciliationReason == nil {
		return false
	}

	if attempt.ReconciliationReason != nil {
		switch *attempt.ReconciliationReason {
		case PaymentResultTimeoutPaymentReconciliationReason, FinancialCoreStatusStillUnknownPaymentReconciliationReason, PaymentSessionCreationTimeoutPaymentReconciliationReason:
		default:
			return false
		}
	}

	switch attempt.State {
	case SubmittedPaymentAttemptState, ReconciliationRequiredPaymentAttemptState, FailedPaymentAttemptState, CanceledPaymentAttemptState:
		return true
	default:
		return false
	}
}

// CheckoutSEPAdmissionMayExist restricts journal projection work to checkout
// payments with the durable original Create command or a replacement lineage.
func CheckoutSEPAdmissionMayExist(attempt PaymentAttempt) bool {
	return attempt.Purpose == CheckoutFirstInstallmentFinancialCorePaymentPurpose &&
		(attempt.ClosedBySepAdmissionCommandID != nil || attempt.ReplacementSepAdmissionCommandID != nil ||
			(len(attempt.FinancialSessionCreateRequest) != 0 && attempt.FinancialPaymentIntentID != nil && attempt.FinancialPaymentAttemptID != nil))
}

// CheckoutSEPHistoryBlocksLocalTermination protects the old financial exposure
// after an admitted successor has become the selected attempt. Closure of
// customer action is not financial clearance of the historical payment.
func CheckoutSEPHistoryBlocksLocalTermination(current PaymentAttempt, attempts []PaymentAttempt) bool {
	if current.FinancialPositiveObservedAt != nil || current.FinancialAccountingReceiptID != nil {
		return true
	}
	if current.ReplacementSepAdmissionCommandID == nil {
		return false
	}
	for _, attempt := range attempts {
		if attempt.ID == current.ID {
			continue
		}
		if attempt.Purpose == CheckoutFirstInstallmentFinancialCorePaymentPurpose &&
			(!attempt.FinancialOutcomeResolved || attempt.FinancialPositiveObservedAt != nil || attempt.FinancialPaidAt != nil || attempt.AppliedAt != nil || attempt.State == SucceededPaymentAttemptState) {
			return true
		}
	}
	return false
}
