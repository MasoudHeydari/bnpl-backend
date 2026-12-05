package permission

// Admin-panel BNPL permissions from the Identity/FC catalog.

var (
	PoliciesReadAny     = permission("bnpl:policies:read:any", "Read business policies", "Allows reading policy definitions, versions and assignments.")
	PoliciesManageAny   = permission("bnpl:policies:manage:any", "Manage business policy drafts", "Allows creating and editing draft policy definitions.")
	PoliciesPublishAny  = permission("bnpl:policies:publish:any", "Publish business policies", "Allows approving a draft created by another administrator.")
	PoliciesActivateAny = permission("bnpl:policies:activate:any", "Activate business policies", "Allows managing effective policy assignment intervals.")

	FinancingPlansReadAny = permission(
		"bnpl:financingplans:read:any",
		"Read any BNPL financing plan",
		"Allows an administrator to read BNPL financing plans and their versions.",
	)
	FinancingPlansManageAny = permission(
		"bnpl:financingplans:manage:any",
		"Manage any BNPL financing plan",
		"Allows an administrator to create, version, publish, activate, and retire BNPL financing plans.",
	)

	BusinessPartnersReadAny = permission(
		"bnpl:businesspartners:read:any",
		"Read any BNPL business partner",
		"Allows an administrator to read business partners and their memberships.",
	)
	BusinessPartnersManageAny = permission(
		"bnpl:businesspartners:manage:any",
		"Manage any BNPL business partner",
		"Allows an administrator to onboard and manage business partners.",
	)
	BusinessPartnerMembershipsManageAny = permission(
		"bnpl:businesspartners:memberships:manage:any",
		"Manage any BNPL business partner membership",
		"Allows an administrator to submit, activate, suspend, reactivate, terminate, and transfer organizational credit memberships.",
	)

	CustomersReadAny = permission(
		"bnpl:customers:read:any",
		"Read any BNPL customer",
		"Allows an administrator to read BNPL customer profiles.",
	)
	CustomersBlockAny = permission(
		"bnpl:customers:block:any",
		"Block any BNPL customer",
		"Allows an administrator to block BNPL customers.",
	)
	CustomersUnblockAny = permission(
		"bnpl:customers:unblock:any",
		"Unblock any BNPL customer",
		"Allows an administrator to unblock BNPL customers.",
	)
	DecisionsCreateOnBehalf = permission(
		"bnpl:decisions:create:onbehalf",
		"Create BNPL decisions on behalf",
		"Allows an administrator to create BNPL checkout decisions on behalf of a customer.",
	)
	DecisionsReadAny = permission(
		"bnpl:decisions:read:any",
		"Read any BNPL decision",
		"Allows an administrator to read BNPL checkout decisions.",
	)
	DecisionsOverrideAny = permission(
		"bnpl:decisions:override:any",
		"Override any BNPL decision",
		"Allows an administrator to override BNPL checkout decisions.",
	)
	CreditLimitsReadAny = permission(
		"bnpl:creditlimits:read:any",
		"Read any BNPL credit limit",
		"Allows an administrator to read BNPL credit limits.",
	)
	CreditLimitsUpdateAny = permission(
		"bnpl:creditlimits:update:any",
		"Update any BNPL credit limit",
		"Allows an administrator to update BNPL credit limits.",
	)
	CreditAllocationsReadAny = permission(
		"bnpl:credit:allocations:read:any",
		"Read any BNPL credit allocation",
		"Allows an administrator to read BNPL credit eligibility and allocation configuration.",
	)
	CreditAllocationsManageAny = permission(
		"bnpl:credit:allocations:manage:any",
		"Manage any BNPL credit allocation",
		"Allows an administrator to configure BNPL credit groups, eligibility, and allocation rules.",
	)
	CreditRequestsReadAny = permission(
		"bnpl:credit:requests:read:any",
		"Read any BNPL credit request",
		"Allows an administrator to read pending BNPL credit requests.",
	)
	ContractsCreateOnBehalf = permission(
		"bnpl:contracts:create:onbehalf",
		"Create BNPL contracts on behalf",
		"Allows an administrator to create BNPL contracts on behalf of a customer.",
	)
	ContractsReadAny = permission(
		"bnpl:contracts:read:any",
		"Read any BNPL contract",
		"Allows an administrator to read BNPL contracts.",
	)
	ContractsSubmitOnBehalf = permission(
		"bnpl:contracts:submit:onbehalf",
		"Submit BNPL contracts on behalf",
		"Allows an administrator to submit BNPL contracts on behalf of a customer.",
	)
	ContractsCancelAny = permission(
		"bnpl:contracts:cancel:any",
		"Cancel any BNPL contract",
		"Allows an administrator to cancel BNPL contracts.",
	)
	ContractsApprove = permission(
		"bnpl:contracts:approve",
		"Approve BNPL contracts",
		"Allows an administrator to approve BNPL contracts.",
	)
	ContractsReject = permission(
		"bnpl:contracts:reject",
		"Reject BNPL contracts",
		"Allows an administrator to reject BNPL contracts.",
	)
	ContractsOverrideAny = permission(
		"bnpl:contracts:override:any",
		"Override any BNPL contract",
		"Allows an administrator to override BNPL contract handling.",
	)
	RepaymentPlansReadAny = permission(
		"bnpl:repaymentplans:read:any",
		"Read any BNPL repayment plan",
		"Allows an administrator to read BNPL repayment plans.",
	)
	InstallmentsReadAny = permission(
		"bnpl:installments:read:any",
		"Read any BNPL installment",
		"Allows an administrator to read BNPL installments.",
	)
	InstallmentsRescheduleAny = permission(
		"bnpl:installments:reschedule:any",
		"Reschedule any BNPL installment",
		"Allows an administrator to reschedule BNPL installments.",
	)
	PaymentsReadAny = permission(
		"bnpl:payments:read:any",
		"Read any BNPL payment",
		"Allows an administrator to read BNPL payments.",
	)
	PaymentsRefundAny = permission(
		"bnpl:payments:refund:any",
		"Refund any BNPL payment",
		"Allows an administrator to refund BNPL payments.",
	)
	MerchantsReadAny = permission(
		"bnpl:merchants:read:any",
		"Read any BNPL merchant",
		"Allows an administrator to read BNPL merchant profiles.",
	)
	MerchantsCreditProductsUpdateAny = permission(
		"bnpl:merchants:creditkinds:update:any",
		"Update any BNPL merchant credit kind eligibility",
		"Allows an administrator to enable or disable BNPL credit kinds (pay_in_installments, pay_next_month) for a merchant.",
	)
	StoresReadAny = permission(
		"bnpl:stores:read:any",
		"Read any BNPL store",
		"Allows an administrator to read BNPL stores.",
	)
	BranchesReadAny = permission(
		"bnpl:outlets:read:any",
		"Read any BNPL branch",
		"Allows an administrator to read BNPL branches.",
	)
	ReportsReadAny = permission(
		"bnpl:reports:read:any",
		"Read any BNPL report",
		"Allows an administrator to read BNPL reports.",
	)
	ReportsExportAny = permission(
		"bnpl:reports:export:any",
		"Export any BNPL report",
		"Allows an administrator to export BNPL reports.",
	)
	AuditsReadAny = permission(
		"bnpl:audits:read:any",
		"Read any BNPL audit",
		"Allows an administrator to read BNPL audit records.",
	)
)

var adminPanel = []Permission{
	PoliciesReadAny, PoliciesManageAny, PoliciesPublishAny, PoliciesActivateAny,
	FinancingPlansReadAny, FinancingPlansManageAny,
	BusinessPartnersReadAny, BusinessPartnersManageAny, BusinessPartnerMembershipsManageAny,
	CustomersReadAny,
	CustomersBlockAny,
	CustomersUnblockAny,
	DecisionsCreateOnBehalf,
	DecisionsReadAny,
	DecisionsOverrideAny,
	CreditLimitsReadAny,
	CreditLimitsUpdateAny,
	CreditAllocationsReadAny,
	CreditAllocationsManageAny,
	CreditRequestsReadAny,
	ContractsCreateOnBehalf,
	ContractsReadAny,
	ContractsSubmitOnBehalf,
	ContractsCancelAny,
	ContractsApprove,
	ContractsReject,
	ContractsOverrideAny,
	RepaymentPlansReadAny,
	InstallmentsReadAny,
	InstallmentsRescheduleAny,
	PaymentsReadAny,
	PaymentsRefundAny,
	MerchantsReadAny,
	MerchantsCreditProductsUpdateAny,
	StoresReadAny,
	BranchesReadAny,
	ReportsReadAny,
	ReportsExportAny,
	AuditsReadAny,
}

// AdminPanel returns a defensive copy of admin-panel catalog permissions.
func AdminPanel() []Permission {
	return clonePermissions(adminPanel)
}
