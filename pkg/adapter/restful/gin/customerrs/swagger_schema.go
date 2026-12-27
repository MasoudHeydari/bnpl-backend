package customerrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// ContractSchema is a schema-only current-contract list item.
type ContractSchema contractResponse

// ActiveContractsListSuccessSchema is a schema-only success envelope for listing current contracts.
//
// Data is the contract array returned by SerKeyset. Meta.pagination carries
// keyset pagination state when present.
type ActiveContractsListSuccessSchema struct {
	Data []ContractSchema          `json:"data"`
	Meta serdser.SuccessMetaKeyset `json:"meta"`
}

// InstallmentSchema is a schema-only installment schedule row.
type ContractInstallmentSchema contractInstallmentResponse

// NextPayableInstallmentSchema is a schema-only next-payable installment object.
type NextPayableInstallmentSchema nextPayableInstallmentResponse

// GetResponseSchema is a schema-only contract installment list payload.
type GetResponseSchema getResponse

// GetSuccessSchema is a schema-only success envelope for contract installment listing.
type GetSuccessSchema struct {
	Data GetResponseSchema               `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// PaymentSchema is a schema-only installment payment history item.
type PaymentSchema paymentResponse

// PaymentsListSuccessSchema is a schema-only success envelope for listing installment payments.
//
// Data is the payment array returned by SerKeyset. Meta.pagination carries
// keyset pagination state when present.
type PaymentsListSuccessSchema struct {
	Data []PaymentSchema           `json:"data"`
	Meta serdser.SuccessMetaKeyset `json:"meta"`
}

// UnpaidInstallmentSchema is a schema-only unpaid-installment list item.
type UnpaidInstallmentSchema unpaidInstallmentResponse

// UnpaidInstallmentsListDataSchema is the structured data payload for listing
// unpaid installments together with the customer-wide repayment summary.
type UnpaidInstallmentsListDataSchema unpaidInstallmentsListData

// UnpaidInstallmentsListSuccessSchema is a schema-only success envelope for listing unpaid installments.
//
// Data carries both the current installment page and the customer-wide
// repayment summary. Meta.pagination carries keyset pagination state.
type UnpaidInstallmentsListSuccessSchema struct {
	Data UnpaidInstallmentsListDataSchema `json:"data"`
	Meta serdser.SuccessMetaKeyset        `json:"meta"`
}
