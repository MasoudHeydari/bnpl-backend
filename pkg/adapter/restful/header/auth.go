package header

const (
	// AuthSubjectID carries the authenticated external subject UUID issued by
	// Identity Service (x-auth-subject-id). It maps to customer_profiles.external_subject_id
	// and is never the internal customer_profiles.id primary key.
	AuthSubjectID = "x-auth-subject-id"

	// AuthTenantID carries the authenticated tenant UUID.
	AuthTenantID = "x-auth-tenant-id"

	// AuthContextID carries the authenticated business-context UUID.
	AuthContextID = "x-auth-context-id"

	// AuthPermissions carries comma-separated gateway permissions.
	AuthPermissions = "x-auth-permissions"

	// AuthMerchantID is the Merchant identity resolved by the trusted Gateway.
	AuthMerchantID = "x-auth-merchant-id"

	// AuthOutletScope is the resolved merchant-wide or selected-outlet grant.
	AuthOutletScope = "x-auth-outlet-scope"

	// AuthOutletIDs carries the compact JSON array of authorized outlet UUIDs.
	AuthOutletIDs = "x-auth-outlet-ids"

	// AuthMobileNumber is reserved for trusted ingress only. Envoy currently
	// strips it without projecting the JWT mobile claim. Credit APIs resolve
	// the authenticated Subject directly and must not consume this header.
	AuthMobileNumber = "x-auth-mobile-number"
)
