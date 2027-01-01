// Package financingplanuc implements the administrative Financing Plan use
// cases: creating plans, drafting and publishing immutable versions,
// activating a plan on a published version, retiring plans, and reading them.
//
// A Financing Plan is the repayment arrangement (installment count, initial
// payment, schedule) for a credit kind. It is independent from Policy Maker:
// plans describe WHAT the arrangement is; Policy Maker policies keep deciding
// WHO is eligible and which terms apply at checkout.
//
// Phase 2 scope: checkout still uses the installment fields of the configured
// Checkout Policy. Phase 5 integration point: a Checkout Policy configuration
// will carry an optional financing_plan_code; the checkout resolver will then
// load the plan, require status active, and read the terms of the version
// named by current_version instead of the inline installment fields. Existing
// published versions never change, so contracts keep pointing at the exact
// terms they were originated with.
package financingplanuc
