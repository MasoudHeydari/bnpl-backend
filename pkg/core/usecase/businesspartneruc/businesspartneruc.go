// Package businesspartneruc implements the BusinessPartner foundation use
// cases: creating and reading business partners (legal-entity organizations
// that sponsor organizational credit).
//
// A business partner is validated against the Identity Service organization
// reference OUTSIDE any database transaction, then persisted. The integration
// fails closed: an unknown, blocked, unreachable, or non-ACTIVE organization
// never produces a BusinessPartner.
//
// Organizational credit activation must additionally call
// GuaranteeValidator.EnsureActiveGuarantee. Production wiring must inject a real
// validator; RequireGuarantee fails closed until one exists.
package businesspartneruc
