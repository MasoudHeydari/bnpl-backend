package model

// CreditScope identifies which credit pool a credit owner currently draws from.
//
// CreditScope is internal-only. It must not be exposed on the public customer
// API; customers never choose or observe a scope. Scope transfer is a governed
// BNPL operation recorded with a credit_scope decision, and it is blocked while
// the credit owner has an open BusinessPartnerMembership.
type CreditScope string

const (
	// PersonalCreditScope is the credit owner's own personal credit.
	PersonalCreditScope CreditScope = "personal"

	// OrganizationalCreditScope is credit sponsored by a business partner
	// through an active membership.
	OrganizationalCreditScope CreditScope = "organizational"
)

// IsValid reports whether the scope is known by the domain.
func (s CreditScope) IsValid() bool {
	switch s {
	case PersonalCreditScope, OrganizationalCreditScope:
		return true

	default:
		return false
	}
}

// String returns the database/wire scope value.
func (s CreditScope) String() string { return string(s) }
