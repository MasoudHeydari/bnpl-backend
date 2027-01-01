package customeraccountuc

import (
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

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
	// FinancingPlan is the immutable plan sold on this contract.
	FinancingPlan model.FinancingPlanPresentation

	// InstallmentCount is the number of installments in the schedule.
	InstallmentCount int
	// Status is the current lifecycle status.
	Status model.ContractStatus
	// CreatedAt is when the record was created.
	CreatedAt time.Time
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

// NextPayableInstallmentView identifies a representative unblocked installment
// on the customer-wide earliest outstanding business day.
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
	// HasPendingPayment is true when a payment attempt or Collection claim is unresolved.
	HasPendingPayment bool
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
	// HasPendingPayment is true when a payment attempt or Collection claim is unresolved.
	HasPendingPayment bool
}

// RepaymentNextPayable describes one earliest-day payment candidate and its observed blockers.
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
	// HasPendingPayment is true when a payment attempt or Collection claim is unresolved.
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
	// NextPayable is a display representative, not an exclusive priority.
	NextPayable *RepaymentNextPayable
	// NextPayableInstallments includes all outstanding candidates on the earliest business day.
	NextPayableInstallments []RepaymentNextPayable
	// HasPendingPayment is true when any earliest-day candidate has an unresolved repayment.
	HasPendingPayment bool
}

// Payment is an API-facing finalized installment payment history summary.
type Payment struct {
	// ID uniquely identifies the record.
	ID uuid.UUID
	// RecordType distinguishes an actual attempt from a committed Collection allocation.
	RecordType model.PaymentHistoryRecordType
	// CollectionID and ReceiptID are local BNPL identities for Collection records.
	CollectionID *uuid.UUID
	ReceiptID    *uuid.UUID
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
