package model

import "time"

// MerchantSale is the historical sale projection. Contract status and remaining
// principal describe servicing; completed_at and its method describe the sale.
type MerchantSale struct {
	ID                            ContractID               `db:"id"`
	CustomerID                    CustomerID               `db:"customer_id"`
	MerchantOutletID              *MerchantOutletID        `db:"merchant_outlet_id"`
	PurchaseChannel               PurchaseChannel          `db:"purchase_channel"`
	RequestedAmountMinor          uint64                   `db:"requested_amount_minor"`
	RemainingPrincipalAmountMinor uint64                   `db:"remaining_principal_amount_minor"`
	Currency                      Currency                 `db:"currency"`
	InstallmentCount              int                      `db:"installment_count"`
	Status                        ContractStatus           `db:"status"`
	ActivatedAt                   *time.Time               `db:"activated_at"`
	CreatedAt                     time.Time                `db:"created_at"`
	CheckoutCompletedAt           time.Time                `db:"checkout_completed_at"`
	CompletionMethod              CheckoutCompletionMethod `db:"completion_method"`
}
