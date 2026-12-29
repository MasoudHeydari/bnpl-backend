package model

import "time"

// PointPurchaseReceipt reuses the opaque Contract ID as the tracking reference
// already visible in authorized Merchant Sales. It exists only after durable
// automatic completion, never on redirects, pending attempts or denials.
// Merchant-only fees and payout economics are deliberately absent.
type PointPurchaseReceipt struct {
	ID                   ContractID             `json:"receipt_id"`
	BuyerReference       CustomerID             `json:"buyer_reference"`
	MerchantDisplayName  string                 `json:"merchant_display_name"`
	PurchaseChannel      PurchaseChannel        `json:"purchase_channel"`
	PlanID               FinancingPlanID        `json:"plan_id"`
	PlanVersionID        FinancingPlanVersionID `json:"plan_version_id"`
	PlanCode             string                 `json:"plan_code"`
	CreditKind           CreditKind             `json:"credit_kind"`
	InstallmentCount     int                    `json:"installment_count"`
	RequestedAmountMinor uint64                 `json:"requested_amount_minor"`
	// Nil expresses an unresolved/missing local payment observation, not zero received.
	UpfrontReceivedMinor *uint64               `json:"upfront_received_minor"`
	FinancedAmountMinor  uint64                `json:"financed_amount_minor"`
	Currency             Currency              `json:"currency"`
	PurchasedAt          time.Time             `json:"purchased_at"`
	CompletedAt          time.Time             `json:"completed_at"`
	PurchaseStatus       CheckoutSessionStatus `json:"purchase_status"`
	ContractStatus       ContractStatus        `json:"contract_status"`
	Description          string                `json:"description,omitempty"`
}
