package permission

// Outlet-panel BNPL permissions from the Identity/FC catalog.

var (
	OutletProfileReadOutlet = permission(
		"bnpl:outlets:read:outlet",
		"Read outlet BNPL profile",
		"Allows an outlet operator to read the authenticated outlet BNPL profile.",
	)
	CheckoutSessionsCreateOutlet = permission(
		"bnpl:checkoutsessions:create:outlet",
		"Create outlet BNPL checkout sessions",
		"Allows an outlet operator to create BNPL checkout sessions for the authenticated outlet.",
	)
	CheckoutSessionsReadOutlet = permission(
		"bnpl:checkoutsessions:read:outlet",
		"Read outlet BNPL checkout sessions",
		"Allows an outlet operator to read BNPL checkout sessions for the authenticated outlet.",
	)
	ContractsReadOutlet = permission(
		"bnpl:contracts:read:outlet",
		"Read outlet BNPL contracts",
		"Allows an outlet operator to read BNPL contracts for the authenticated outlet.",
	)
	PaymentsReadOutlet = permission(
		"bnpl:payments:read:outlet",
		"Read outlet BNPL payments",
		"Allows an outlet operator to read BNPL payments for the authenticated outlet.",
	)
)

var outletPanel = []Permission{
	OutletProfileReadOutlet,
	CheckoutSessionsCreateOutlet,
	CheckoutSessionsReadOutlet,
	ContractsReadOutlet,
	PaymentsReadOutlet,
}

// OutletPanel returns a defensive copy of outlet-panel catalog permissions.
func OutletPanel() []Permission {
	return clonePermissions(outletPanel)
}
