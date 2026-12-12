package model

// CreditOwnerObligations counts what a credit owner still owes or has in
// flight, including unreleased checkout claims. Termination of a membership and
// transfer of credit scope are allowed only when every field is zero.
type CreditOwnerObligations struct {
	// OpenContracts counts contracts that are payment_pending, active,
	// canceling, or defaulted.
	OpenContracts uint64

	// UnpaidInstallments counts scheduled, due, and overdue installments of
	// the owner's contracts, including installments whose due date is in the
	// future.
	UnpaidInstallments uint64

	// OpenPaymentAttempts counts payment attempts that are not yet resolved
	// (created, submitted, reconciliation_required, manual_review_required).
	OpenPaymentAttempts uint64

	// OpenRepaymentBatches counts unresolved batch payments and active installment claims.
	OpenRepaymentBatches uint64

	// ExposureAmountMinor is committed financed principal across all of the
	// owner's credit accounts.
	ExposureAmountMinor uint64

	// UnreleasedCheckoutClaims counts checkout sessions that still hold an
	// exclusive credit-owner checkout claim (released_at IS NULL).
	UnreleasedCheckoutClaims uint64
}

// HasOpen reports whether any obligation blocks termination or scope transfer.
func (o CreditOwnerObligations) HasOpen() bool {
	return o.OpenContracts > 0 ||
		o.UnpaidInstallments > 0 ||
		o.OpenPaymentAttempts > 0 ||
		o.OpenRepaymentBatches > 0 ||
		o.ExposureAmountMinor > 0 ||
		o.UnreleasedCheckoutClaims > 0
}
