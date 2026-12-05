// Package purchasegate decides whether a credit owner may start new BNPL
// purchases under its current credit scope and business partner membership.
//
// The gate is the single purchase-eligibility check shared by customer credit
// summaries, checkout decisions, checkout sessions (through the decision and
// contract guards), and shared-credit enrollment. It is read-only, runs inside
// the caller's transaction, and never performs network I/O.
//
// Purchase gating blocks only the start of NEW financing. Reconciliation,
// repayment, and cancellation of already-started payments never consult it.
package purchasegate
