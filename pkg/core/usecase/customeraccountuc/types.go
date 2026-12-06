package customeraccountuc

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

// ListActiveContractsInput identifies the authenticated external customer and keyset page.
//
// ExternalSubjectID is the Identity Service subject ID (x-auth-subject-id /
// customer_profiles.external_subject_id), not customer_profiles.id and not
// ExternalCustomerID.
type ListActiveContractsInput struct {
	// ExternalSubjectID is the Identity Service subject mapped to customer_profiles.external_subject_id.
	ExternalSubjectID model.ExternalSubjectID
	// Page carries pagination request or response metadata.
	Page pagination.KeysetRequest
}

// ActiveContract is an API-facing current purchased-order summary (active or canceling).
type ActiveContract struct {
	// ID uniquely identifies the record.
	ID model.ContractID
	// MerchantProfileID identifies the merchant profile.
	MerchantProfileID model.MerchantProfileID
	// MerchantOutletID identifies the merchant branch profile when present.
	MerchantOutletID *model.MerchantOutletID
	// RequestedAmountMinor is the requested amount in minor currency units.
	RequestedAmountMinor uint64
	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency
	// CreditKind identifies the independent credit account that financed the contract.
	CreditKind model.CreditKind
	// FinancingPlanCode is the frozen Financing Plan code sold on the contract.
	FinancingPlanCode string
	// RepaymentPlan identifies the installment arrangement derived from the
	// contractual installment count. Empty for monthly credit.
	RepaymentPlan model.RepaymentPlanKind
	// InstallmentCount is the number of installments in the schedule.
	InstallmentCount int
	// Status is the current lifecycle status.
	Status model.ContractStatus
	// CreatedAt is when the record was created.
	CreatedAt time.Time
}

// ListActiveContractsOutput carries the current contract page and keyset pagination metadata.
type ListActiveContractsOutput struct {
	// Contracts lists the matching contracts.
	Contracts []ActiveContract
	// Page carries pagination request or response metadata.
	Page pagination.KeysetMeta
}

// GetContractInstallmentsInput identifies the authenticated external customer and target contract.
//
// ExternalSubjectID is the Identity Service subject ID (x-auth-subject-id /
// customer_profiles.external_subject_id), not customer_profiles.id and not
// ExternalCustomerID.
type GetContractInstallmentsInput struct {
	// ExternalSubjectID is the Identity Service subject mapped to customer_profiles.external_subject_id.
	ExternalSubjectID model.ExternalSubjectID
	// ContractID identifies the contract.
	ContractID model.ContractID
}

// InstallmentView is the API-facing installment schedule row.
type InstallmentView struct {
	// ID uniquely identifies the record.
	ID model.InstallmentID
	// InstallmentOrder is the 1-based order of the installment in the schedule.
	InstallmentOrder int
	// TotalAmountMinor is the total amount in minor currency units.
	TotalAmountMinor uint64
	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency
	// DueAt is when the installment becomes due.
	DueAt time.Time
	// Status is the current lifecycle status.
	Status model.InstallmentStatus
	// PaidAt is when payment occurred, if applicable.
	PaidAt *time.Time
}

// NextPayableInstallmentView identifies the next installment that may be paid
// under sequential repayment rules, including the current customer-payable amount.
type NextPayableInstallmentView struct {
	// ID uniquely identifies the record.
	ID model.InstallmentID
	// InstallmentOrder is the 1-based order of the installment in the schedule.
	InstallmentOrder int
	// PayableAmountMinor is the current customer-payable amount in minor currency units.
	PayableAmountMinor uint64
	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency
	// DueAt is when the installment becomes due.
	DueAt time.Time
	// Status is the current lifecycle status.
	Status model.InstallmentStatus
}

// GetContractInstallmentsOutput carries the contract order summary and installment schedule.
type GetContractInstallmentsOutput struct {
	// ContractID identifies the contract.
	ContractID model.ContractID
	// RequestedAmountMinor is the requested amount in minor currency units.
	RequestedAmountMinor uint64
	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency
	// CreditKind identifies the independent credit account that financed the contract.
	CreditKind model.CreditKind
	// FinancingPlanCode is the frozen Financing Plan code sold on the contract.
	FinancingPlanCode string
	// RepaymentPlan identifies the installment arrangement derived from the
	// contractual installment count. Empty for monthly credit.
	RepaymentPlan model.RepaymentPlanKind
	// InstallmentCount is the number of installments in the schedule.
	InstallmentCount int
	// Status is the current lifecycle status.
	Status model.ContractStatus
	// CreatedAt is when the record was created.
	CreatedAt time.Time
	// NextPayable describes the next payable installment when one exists.
	NextPayable *NextPayableInstallmentView
	// Installments lists the installment views or records.
	Installments []InstallmentView
}

// ListUnpaidInstallmentsInput identifies the authenticated external customer and keyset page.
//
// ExternalSubjectID is the Identity Service subject ID (x-auth-subject-id /
// customer_profiles.external_subject_id), not customer_profiles.id and not
// ExternalCustomerID.
type ListUnpaidInstallmentsInput struct {
	// ExternalSubjectID is the Identity Service subject mapped to customer_profiles.external_subject_id.
	ExternalSubjectID model.ExternalSubjectID
	// Page carries pagination request or response metadata.
	Page pagination.KeysetRequest
}

// UnpaidInstallment is an API-facing unpaid installment summary.
type UnpaidInstallment struct {
	// CustomerPayableAmountMinor is the current complete cash obligation; nil requires reconciliation.
	CustomerPayableAmountMinor *uint64

	// ID uniquely identifies the record.
	ID model.InstallmentID
	// ContractID identifies the contract.
	ContractID model.ContractID
	// MerchantProfileID identifies the merchant profile.
	MerchantProfileID model.MerchantProfileID
	// MerchantOutletID identifies the merchant branch profile when present.
	MerchantOutletID *model.MerchantOutletID
	// InstallmentOrder is the 1-based order of the installment in the schedule.
	InstallmentOrder int
	// PrincipalAmountMinor is the installment principal in minor units.
	PrincipalAmountMinor uint64
	// TotalAmountMinor is the total amount in minor currency units.
	TotalAmountMinor uint64
	// LateFeeAmountMinor is the sum of non-canceled customer late_fee charges.
	LateFeeAmountMinor uint64
	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency
	// DueAt is when the installment becomes due.
	DueAt time.Time
	// GracePeriodDays is the contractual grace snapshot.
	GracePeriodDays uint
	// Status is the current lifecycle status.
	Status model.InstallmentStatus
	// PaidAt is when payment occurred, if applicable.
	PaidAt *time.Time
}

// RepaymentDueInstallment is one contractually due unpaid installment in the
// customer-wide repayment summary.
type RepaymentDueInstallment struct {
	CustomerPayableAmountMinor *uint64

	// ID uniquely identifies the installment.
	ID model.InstallmentID
	// ContractID identifies the owning contract.
	ContractID model.ContractID
	// InstallmentOrder is the 1-based order in the contract schedule.
	InstallmentOrder int
	// TotalAmountMinor is the installment total in minor units.
	TotalAmountMinor uint64
	// Currency is the ISO currency.
	Currency model.Currency
	// DueAt is when the installment became or becomes due.
	DueAt time.Time
	// Status is the current lifecycle status.
	Status model.InstallmentStatus
	// HasPendingPayment is true when a non-terminal payment attempt exists.
	HasPendingPayment bool
}

// RepaymentNextPayable identifies the server-selected next payment target.
type RepaymentNextPayable struct {
	OutstandingAmountMinor uint64
	PaymentBlockReason     string
	// InstallmentID identifies the priority installment.
	InstallmentID model.InstallmentID
	// ContractID identifies the owning contract.
	ContractID model.ContractID
	// InstallmentOrder is the 1-based order in the contract schedule.
	InstallmentOrder int
	// PayableAmountMinor is the customer-payable amount when known.
	PayableAmountMinor uint64
	// Currency is the ISO currency.
	Currency model.Currency
	// DueAt is when the installment became or becomes due.
	DueAt time.Time
	// Status is the current lifecycle status.
	Status model.InstallmentStatus
	// HasPendingPayment is true when a non-terminal payment attempt exists.
	HasPendingPayment bool
	// PayableAmountKnown is false when component arithmetic cannot produce a positive payment.
	PayableAmountKnown bool
}

// RepaymentSummary is the customer-wide repayment position, independent of the
// current unpaid-installments page.
type RepaymentSummary struct {
	// DueInstallments lists every currently due unpaid installment.
	DueInstallments []RepaymentDueInstallment
	// DueCount is the number of currently due unpaid installments.
	DueCount int
	// UnpaidCount is the total unpaid installment count across active contracts.
	UnpaidCount int
	// NextPayable is the globally highest-priority payable installment when one exists.
	NextPayable *RepaymentNextPayable
	// HasPendingPayment is true when the next payable target has a non-terminal attempt.
	HasPendingPayment bool
}

// ListUnpaidInstallmentsOutput carries the unpaid installment page, customer-wide
// repayment summary, and keyset pagination metadata.
type ListUnpaidInstallmentsOutput struct {
	// Installments lists the installment views or records for the current page.
	Installments []UnpaidInstallment
	// Repayment is the customer-wide repayment position (not page-scoped).
	Repayment RepaymentSummary
	// Page carries pagination request or response metadata.
	Page pagination.KeysetMeta
}

// ListPaymentsInput identifies the authenticated external customer and keyset page.
//
// ExternalSubjectID is the Identity Service subject ID (x-auth-subject-id /
// customer_profiles.external_subject_id), not customer_profiles.id and not
// ExternalCustomerID.
type ListPaymentsInput struct {
	// ExternalSubjectID is the Identity Service subject mapped to customer_profiles.external_subject_id.
	ExternalSubjectID model.ExternalSubjectID
	// Page carries pagination request or response metadata.
	Page pagination.KeysetRequest
}

// Payment is an API-facing finalized installment payment attempt summary.
type Payment struct {
	// ID uniquely identifies the record.
	ID model.PaymentAttemptID
	// ContractID identifies the contract.
	ContractID model.ContractID
	// InstallmentID identifies the installment.
	InstallmentID model.InstallmentID
	// AmountMinor is the amount in minor currency units.
	AmountMinor uint64
	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency
	// Status is the current lifecycle status.
	Status model.PaymentAttemptState
	// Purpose classifies the payment purpose.
	Purpose model.FinancialCorePaymentPurpose
	// CreatedAt is when the record was created.
	CreatedAt time.Time
	// CompletedAt is when the payment attempt completed, if finalized.
	CompletedAt *time.Time
}

// ListPaymentsOutput carries the payment page and keyset pagination metadata.
type ListPaymentsOutput struct {
	// Payments lists the payment records.
	Payments []Payment
	// Page carries pagination request or response metadata.
	Page pagination.KeysetMeta
}
