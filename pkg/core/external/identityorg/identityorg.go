// Package identityorg defines BNPL's port to the Identity Service organization
// reference.
//
// The Identity Service is the sole authority for legal-entity organizations.
// BNPL reads the organization reference to validate a business partner before
// persisting it; it never creates or mutates organizations. Implementations
// perform network I/O and must never be called inside a database transaction.
//
// The integration fails closed: any unresolved, blocked, or unsupported
// organization state must prevent BNPL from creating or activating a business
// partner.
package identityorg
