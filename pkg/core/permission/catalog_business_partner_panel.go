package permission

// Business-partner BNPL permissions: actions taken by an authorized signatory
// of a business partner (guarantor) rather than by a merchant or an
// administrator.

var (
	AgreementsReadBusinessPartner = permission(
		"bnpl:agreements:read:businesspartner",
		"Read business partner BNPL agreements",
		"Allows an operator of the authenticated business partner to read its BNPL guarantee agreements and their documents.",
	)
	AgreementsAcceptBusinessPartner = permission(
		"bnpl:agreements:accept:businesspartner",
		"Accept business partner BNPL agreement",
		"Allows an authorized signatory of the authenticated business partner to accept a BNPL guarantee agreement.",
	)
	ObligationsReadBusinessPartner = permission(
		"bnpl:obligations:read:businesspartner",
		"Read business partner obligations",
		"Allows an authorized operator of a business partner to list the contracts and unpaid installments the partner stood behind, including those of terminated memberships and expired guarantees.",
	)
	PaymentsStartBusinessPartner = permission(
		"bnpl:payments:start:businesspartner",
		"Start business partner repayment",
		"Allows an authorized operator of a business partner to start an installment repayment funded by the partner on behalf of the debtor customer.",
	)
)

var businessPartnerPanel = []Permission{
	AgreementsReadBusinessPartner,
	AgreementsAcceptBusinessPartner,
	ObligationsReadBusinessPartner,
	PaymentsStartBusinessPartner,
}

// BusinessPartnerPanel returns a defensive copy of business-partner catalog permissions.
func BusinessPartnerPanel() []Permission {
	return clonePermissions(businessPartnerPanel)
}
