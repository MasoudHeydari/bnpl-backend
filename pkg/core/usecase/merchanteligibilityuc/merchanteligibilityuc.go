// Package merchanteligibilityuc implements merchant financing plan and
// purchase channel eligibility.
//
// A merchant requests eligibility for a financing plan or a purchase channel;
// an administrator then approves, rejects, suspends, or revokes it. Every
// administrator decision records an immutable Decision with structured reason
// codes and is idempotent through a required command id.
//
// The financing catalog is derived from plan facts until administrators own
// explicit visible/requestable flags: pay-in-4 plans are requestable but never
// auto-active, while pay_next_month ("monthly") plans are visible but neither
// requestable nor activatable for now. Eligibility, even when approved, does
// not activate credit sales by itself: sales additionally require a valid
// cooperation agreement and the local BNPL status gates.
package merchanteligibilityuc
