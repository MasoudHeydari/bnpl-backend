package model

// Checkout decision reason codes are stable machine-readable identifiers.
const (
	ApprovedFullFinancingDecisionReason                      = "APPROVED_FULL_FINANCING"
	PartialApprovalRequiresFirstInstallmentPayDecisionReason = "PARTIAL_APPROVAL_REQUIRES_FIRST_INSTALLMENT_PAYMENT"

	CustomerProfileNotActiveDecisionReason              = "CUSTOMER_PROFILE_NOT_ACTIVE"
	MerchantProfileNotActiveDecisionReason              = "MERCHANT_PROFILE_NOT_ACTIVE"
	MerchantOutletRequiredDecisionReason                = "MERCHANT_OUTLET_REQUIRED"
	MerchantOutletNotActiveDecisionReason               = "MERCHANT_OUTLET_NOT_ACTIVE"
	MerchantOutletDoesNotBelongToMerchantDecisionReason = "MERCHANT_OUTLET_DOES_NOT_BELONG_TO_MERCHANT"
	MerchantSellingPointAmbiguousDecisionReason         = "MERCHANT_SELLING_POINT_AMBIGUOUS"
	MerchantAcceptancePointInvalidDecisionReason        = "MERCHANT_ACCEPTANCE_POINT_INVALID"
	MerchantAcceptancePointNotReadyDecisionReason       = "MERCHANT_ACCEPTANCE_POINT_NOT_READY"
	CurrencyNotSupportedDecisionReason                  = "CURRENCY_NOT_SUPPORTED"
	MerchantAmountCurrencyMismatchDecisionReason        = "MERCHANT_AMOUNT_CURRENCY_MISMATCH"
	CreditLimitMissingDecisionReason                    = "CREDIT_LIMIT_MISSING"
	CreditLimitNotActiveDecisionReason                  = "CREDIT_LIMIT_NOT_ACTIVE"
	CreditLimitExpiredDecisionReason                    = "CREDIT_LIMIT_EXPIRED" //nolint:gosec // G101: decision reason code identifier, not a credential
	NoAvailableCreditDecisionReason                     = "NO_AVAILABLE_CREDIT"

	// MonthlyPreviousCycleUnpaidDecisionReason denies new monthly spending
	// from day 1 of the following Jalali month while prior debt is unpaid.
	MonthlyPreviousCycleUnpaidDecisionReason = "MONTHLY_PREVIOUS_CYCLE_UNPAID"

	// MerchantCreditKindNotEnabledDecisionReason prevents a checkout using
	// a BNPL product not explicitly enabled for this merchant.
	MerchantCreditKindNotEnabledDecisionReason              = "MERCHANT_CREDIT_KIND_NOT_ENABLED"
	RequestedAmountExceedsMerchantLimitDecisionReason       = "REQUESTED_AMOUNT_EXCEEDS_MERCHANT_LIMIT"
	RequestedAmountExceedsSupportedRangeDecisionReason      = "REQUESTED_AMOUNT_EXCEEDS_SUPPORTED_RANGE"
	InstallmentCountNotSupportedDecisionReason              = "INSTALLMENT_COUNT_NOT_SUPPORTED"
	JurisdictionMismatchDecisionReason                      = "JURISDICTION_MISMATCH"
	FinancedAmountTooSmallForInstallmentCountDecisionReason = "FINANCED_AMOUNT_TOO_SMALL_FOR_INSTALLMENT_COUNT"

	// CollectionsGracePeriodExceededDecisionReason is used when at least one
	// outstanding installment has crossed its contractual grace boundary
	// (historical openings under collections_default v1/v2).
	CollectionsGracePeriodExceededDecisionReason = "COLLECTIONS_GRACE_PERIOD_EXCEEDED"

	// CollectionsDefaultEligibilityReachedDecisionReason is used when at least
	// one outstanding installment has crossed its default-entry boundary
	// (collections_default v3: overdue + 90 calendar days).
	CollectionsDefaultEligibilityReachedDecisionReason = "COLLECTIONS_DEFAULT_ELIGIBILITY_REACHED"

	// CollectionsDueInstallmentsSettledDecisionReason is used when every
	// installment whose contractual due date has arrived is fully settled.
	CollectionsDueInstallmentsSettledDecisionReason = "COLLECTIONS_DUE_INSTALLMENTS_SETTLED"

	// CollectionsDefaultBlocksNewCreditDecisionReason denies new financing while
	// the customer is effectively in collections default.
	CollectionsDefaultBlocksNewCreditDecisionReason = "COLLECTIONS_DEFAULT_BLOCKS_NEW_CREDIT"
)
