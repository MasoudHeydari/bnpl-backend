// Package businesspartnerobligationuc lets a BusinessPartner list and pay the
// obligations of the contracts it historically stood behind.
//
// The debtor of every obligation stays the contract customer. The partner is
// only the payer, and the operator who acts for the partner is only the actor.
// A contract stays listable and payable after the membership that linked it
// is terminated or the guarantee behind it expires; paying never touches the
// debtor's credit account status and so cannot revive expired credit.
//
// Payment reuses the installment repayment flow. Until Financial Core accepts
// an organizational payer, the repayment flow persists the attempt and then
// fails closed with a documented "financial core not ready" error instead of
// faking success or falling back to the customer as payer.
package businesspartnerobligationuc
