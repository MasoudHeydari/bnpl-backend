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
)

var businessPartnerPanel = []Permission{
	AgreementsReadBusinessPartner,
	AgreementsAcceptBusinessPartner,
}

// BusinessPartnerPanel returns a defensive copy of business-partner catalog permissions.
func BusinessPartnerPanel() []Permission {
	return clonePermissions(businessPartnerPanel)
}
