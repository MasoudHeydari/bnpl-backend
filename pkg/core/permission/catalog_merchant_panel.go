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
}

// MerchantPanel returns a defensive copy of merchant-panel catalog permissions.
func MerchantPanel() []Permission {
	return clonePermissions(merchantPanel)
}
