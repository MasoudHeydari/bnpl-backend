package permission

// Merchant-panel BNPL permissions from the Identity/FC catalog, plus BNPL-local
// checkout integration-config permissions (return destinations).
// Integration config is deliberately separate from the ordinary checkout
// transaction permissions so a credential that can create and cancel checkouts
// cannot change return URLs.

var (
	MerchantProfileReadMerchant = permission(
		"bnpl:merchantprofile:read:merchant",
		"Read merchant BNPL profile",
		"Allows a merchant operator to read the authenticated merchant BNPL profile.",
	)
	StoresReadMerchant = permission(
		"bnpl:stores:read:merchant",
		"Read merchant BNPL stores",
		"Allows a merchant operator to read stores belonging to the authenticated merchant.",
	)
	OutletsReadMerchant = permission(
		"bnpl:outlets:read:merchant",
		"Read merchant BNPL branches",
		"Allows a merchant operator to read branches belonging to the authenticated merchant.",
	)
	CheckoutSessionsCreateMerchant = permission(
		"bnpl:checkoutsessions:create:merchant",
		"Create merchant BNPL checkout sessions",
		"Allows a merchant operator to create BNPL checkout sessions for the authenticated merchant.",
	)
	CheckoutSessionsReadMerchant = permission(
		"bnpl:checkoutsessions:read:merchant",
		"Read merchant BNPL checkout sessions",
		"Allows a merchant operator to read BNPL checkout sessions for the authenticated merchant.",
	)
	CheckoutReturnDestinationsManageMerchant = permission(
		"bnpl:checkoutreturndestinations:manage:merchant",
		"Manage merchant BNPL checkout return destinations",
		"Allows a merchant operator to register or update browser return destinations for the authenticated merchant.",
	)
	ContractsReadMerchant = permission(
		"bnpl:contracts:read:merchant",
		"Read merchant BNPL contracts",
		"Allows a merchant operator to read BNPL contracts belonging to the authenticated merchant.",
	)
	PaymentsReadMerchant = permission(
		"bnpl:payments:read:merchant",
		"Read merchant BNPL payments",
		"Allows a merchant operator to read BNPL payments related to the authenticated merchant.",
	)
	SettlementsReadMerchant = permission(
		"bnpl:settlements:read:merchant",
		"Read merchant BNPL settlements",
		"Allows a merchant operator to read BNPL settlements for the authenticated merchant.",
	)
	ReportsReadMerchant = permission(
		"bnpl:reports:read:merchant",
		"Read merchant BNPL reports",
		"Allows a merchant operator to read BNPL reports for the authenticated merchant.",
	)
	MerchantTerminalsReadMerchant = permission(
		"bnpl:merchantterminals:read:merchant",
		"Read merchant partner terminals",
		"Allows a merchant operator to read the partner terminal and API-key credential metadata of an outlet within the granted outlet scope.",
	)
	MerchantTerminalsManageMerchant = permission(
		"bnpl:merchantterminals:manage:merchant",
		"Manage merchant partner terminals",
		"Allows a merchant operator to provision, rotate, and retire the partner terminal and API-key credentials of an outlet within the granted outlet scope.",
	)
	MerchantPaymentLinksReadMerchant = permission(
		"bnpl:merchantpaymentlinks:read:merchant",
		"Read merchant payment links",
		"Allows a merchant operator to read payment links belonging to the authenticated merchant.",
	)
	MerchantPaymentLinksManageMerchant = permission(
		"bnpl:merchantpaymentlinks:manage:merchant",
		"Manage merchant payment links",
		"Allows a merchant operator to create, rotate, and revoke payment links belonging to the authenticated merchant.",
	)
	MerchantParticipationsSubmitMerchant = permission(
		"bnpl:merchant:participations:submit:merchant",
		"Submit merchant BNPL participation request",
		"Allows a merchant operator to submit a BNPL participation request for the authenticated merchant.",
	)
	MerchantParticipationsReadMerchant = permission(
		"bnpl:merchant:participations:read:merchant",
		"Read merchant BNPL participation requests",
		"Allows a merchant operator to read the BNPL participation requests of the authenticated merchant.",
	)
	MerchantFinancingEligibilitiesRequestMerchant = permission(
		"bnpl:merchant:financingeligibilities:request:merchant",
		"Request merchant BNPL financing eligibility",
		"Allows a merchant operator to request eligibility for a requestable BNPL financing plan.",
	)
	MerchantFinancingEligibilitiesReadMerchant = permission(
		"bnpl:merchant:financingeligibilities:read:merchant",
		"Read merchant BNPL financing eligibilities",
		"Allows a merchant operator to read the BNPL financing catalog and eligibilities of the authenticated merchant.",
	)
	MerchantPurchaseChannelEligibilitiesRequestMerchant = permission(
		"bnpl:merchant:purchasechanneleligibilities:request:merchant",
		"Request merchant BNPL channel eligibility",
		"Allows a merchant operator to request eligibility for a BNPL purchase channel.",
	)
	MerchantPurchaseChannelEligibilitiesReadMerchant = permission(
		"bnpl:merchant:purchasechanneleligibilities:read:merchant",
		"Read merchant BNPL channel eligibilities",
		"Allows a merchant operator to read the BNPL purchase channel eligibilities of the authenticated merchant.",
	)
	AgreementsReadMerchant = permission(
		"bnpl:agreements:read:merchant",
		"Read merchant BNPL agreements",
		"Allows a merchant operator to read the BNPL cooperation agreements of the authenticated merchant.",
	)
	MerchantCommissionsReadMerchant = permission(
		"bnpl:merchantcommissions:read:merchant",
		"Read merchant BNPL commissions",
		"Allows a merchant-wide operator to read the assessed BNPL commission of contracts belonging to the authenticated merchant.",
	)
	MerchantSettlementsReadMerchant = permission(
		"bnpl:merchantsettlements:read:merchant",
		"Read merchant BNPL settlement plans",
		"Allows a merchant-wide operator to read the BNPL settlement plan and installments of contracts belonging to the authenticated merchant.",
	)
	AgreementsAcceptMerchant = permission(
		"bnpl:agreements:accept:merchant",
		"Accept merchant BNPL agreement",
		"Allows an authorized signatory of the authenticated merchant to accept a BNPL cooperation agreement.",
	)
)

var merchantPanel = []Permission{
	MerchantProfileReadMerchant,
	StoresReadMerchant,
	OutletsReadMerchant,
	CheckoutSessionsCreateMerchant,
	CheckoutSessionsReadMerchant,
	CheckoutReturnDestinationsManageMerchant,
	ContractsReadMerchant,
	PaymentsReadMerchant,
	SettlementsReadMerchant,
	ReportsReadMerchant,
	MerchantTerminalsReadMerchant,
	MerchantTerminalsManageMerchant,
	MerchantPaymentLinksReadMerchant,
	MerchantPaymentLinksManageMerchant,
	MerchantParticipationsSubmitMerchant,
	MerchantParticipationsReadMerchant,
	MerchantFinancingEligibilitiesRequestMerchant,
	MerchantFinancingEligibilitiesReadMerchant,
	MerchantPurchaseChannelEligibilitiesRequestMerchant,
	MerchantPurchaseChannelEligibilitiesReadMerchant,
	AgreementsReadMerchant,
	AgreementsAcceptMerchant,
	MerchantCommissionsReadMerchant,
	MerchantSettlementsReadMerchant,
}

// MerchantPanel returns a defensive copy of merchant-panel catalog permissions.
func MerchantPanel() []Permission {
	return clonePermissions(merchantPanel)
}
