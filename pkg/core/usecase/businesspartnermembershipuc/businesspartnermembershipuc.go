// Package businesspartnermembershipuc implements the organizational credit
// membership lifecycle of a credit owner in a business partner.
//
// Statuses move pending -> active -> suspended <-> active, active or suspended
// -> pending_termination -> terminated, and any open status may terminate
// directly when the owner has no open obligations. Every command locks the
// credit owner row (the credit scope fence) before the membership row, so
// concurrent commands and purchases serialize on one legal person.
//
// Significant transitions record immutable Decisions with structured reason
// codes: activation, suspension, reactivation, termination (and its denial
// while obligations remain open), credit account expiry, and scope transfer.
// Management commands are idempotent through a required command id: replaying
// a command returns the original outcome, and reusing the id for different
// inputs is an idempotency conflict.
//
// Reactivation only clears the membership suspension. It never touches
// collections or other credit usage restrictions, which keep blocking new
// credit independently.
//
// Identity and guarantee validation run outside database transactions.
package businesspartnermembershipuc
