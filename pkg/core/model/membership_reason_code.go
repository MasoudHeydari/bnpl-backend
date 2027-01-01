package model

// Membership and credit-scope decision reason codes are stable
// machine-readable identifiers recorded on significant lifecycle decisions.
const (
	// MembershipEligibilityApprovedDecisionReason records admin approval for a
	// credit owner to join or transfer to a business partner.
	MembershipEligibilityApprovedDecisionReason = "MEMBERSHIP_ELIGIBILITY_APPROVED"

	// MembershipSubmittedDecisionReason records a pending membership created
	// after an approved eligibility decision.
	MembershipSubmittedDecisionReason = "MEMBERSHIP_SUBMITTED"

	// MembershipActivatedDecisionReason records activation backed by an active
	// guarantee.
	MembershipActivatedDecisionReason = "MEMBERSHIP_ACTIVATED"

	// MembershipActivationDeniedOpenObligationsDecisionReason denies activation
	// of a pending membership while contracts, unpaid installments (including
	// future ones), open payment attempts, unreleased checkout claims, or
	// credit exposure remain open.
	MembershipActivationDeniedOpenObligationsDecisionReason = "MEMBERSHIP_ACTIVATION_DENIED_OPEN_OBLIGATIONS"

	// MembershipSuspendedDecisionReason records a membership suspension that
	// blocks organizational purchases.
	MembershipSuspendedDecisionReason = "MEMBERSHIP_SUSPENDED"

	// MembershipReactivatedDecisionReason records removal of the membership
	// suspension only. Other credit-usage restrictions stay in force.
	MembershipReactivatedDecisionReason = "MEMBERSHIP_REACTIVATED"

	// MembershipTerminationRequestedDecisionReason records the start of the
	// termination drain period.
	MembershipTerminationRequestedDecisionReason = "MEMBERSHIP_TERMINATION_REQUESTED"

	// MembershipTerminationCancelledDecisionReason records a withdrawn
	// termination request.
	MembershipTerminationCancelledDecisionReason = "MEMBERSHIP_TERMINATION_CANCELLED"

	// MembershipTerminatedDecisionReason records final termination.
	MembershipTerminatedDecisionReason = "MEMBERSHIP_TERMINATED"

	// MembershipTerminationDeniedOpenObligationsDecisionReason denies
	// termination while contracts, installments, or payment attempts remain
	// open.
	MembershipTerminationDeniedOpenObligationsDecisionReason = "MEMBERSHIP_TERMINATION_DENIED_OPEN_OBLIGATIONS"

	// MembershipCreditAccountsExpiredDecisionReason records expiry of all
	// organizational credit accounts when a membership terminates.
	MembershipCreditAccountsExpiredDecisionReason = "MEMBERSHIP_CREDIT_ACCOUNTS_EXPIRED"

	// CreditScopeTransferredToOrganizationalDecisionReason records a governed
	// personal to organizational scope transfer.
	CreditScopeTransferredToOrganizationalDecisionReason = "CREDIT_SCOPE_TRANSFERRED_TO_ORGANIZATIONAL"

	// CreditScopeTransferDeniedOpenObligationsDecisionReason denies a scope
	// transfer while personal obligations remain open.
	CreditScopeTransferDeniedOpenObligationsDecisionReason = "CREDIT_SCOPE_TRANSFER_DENIED_OPEN_OBLIGATIONS"

	// CreditScopePurchaseBlockedDecisionReason denies a checkout decision
	// because the owner's credit scope does not currently allow purchases
	// (open membership that is not active, or inconsistent scope).
	CreditScopePurchaseBlockedDecisionReason = "CREDIT_SCOPE_PURCHASE_BLOCKED"
)
