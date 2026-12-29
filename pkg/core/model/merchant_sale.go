package model

import "time"

// MerchantSale is the historical sale projection. Contract status and remaining
// principal describe servicing; completed_at and its method describe the sale.
type MerchantSale struct {
	ID                            ContractID                      `db:"id"`
	CustomerID                    CustomerID                      `db:"customer_id"`
	MerchantOutletID              *MerchantOutletID               `db:"merchant_outlet_id"`
	PurchaseChannel               PurchaseChannel                 `db:"purchase_channel"`
	RequestedAmountMinor          uint64                          `db:"requested_amount_minor"`
	RemainingPrincipalAmountMinor uint64                          `db:"remaining_principal_amount_minor"`
	Currency                      Currency                        `db:"currency"`
	InstallmentCount              int                             `db:"installment_count"`
	Status                        ContractStatus                  `db:"status"`
	ActivatedAt                   *time.Time                      `db:"activated_at"`
	CreatedAt                     time.Time                       `db:"created_at"`
	CheckoutCompletedAt           time.Time                       `db:"checkout_completed_at"`
	CompletionMethod              CheckoutCompletionMethod        `db:"completion_method"`
	PointID                       *MerchantAcceptancePointID      `db:"point_id"`
	PointPlanID                   *FinancingPlanID                `db:"point_plan_id"`
	PointPlanVersionID            *FinancingPlanVersionID         `db:"point_plan_version_id"`
	PointPlanCode                 *string                         `db:"point_plan_code"`
	PointCreditKind               *CreditKind                     `db:"point_credit_kind"`
	PointMerchantDisplayName      *string                         `db:"point_merchant_display_name"`
	PointDescription              *string                         `db:"point_description"`
	PointUpfrontReceivedMinor     *uint64                         `db:"point_upfront_received_minor"`
	PointFinancedAmountMinor      *uint64                         `db:"point_financed_amount_minor"`
	PointSettlementPayableMinor   *uint64                         `db:"point_settlement_payable_minor"`
	PointPayoutObservations       []MerchantSalePayoutObservation `db:"point_payout_observations"`
	PointSettlementPlanStatus     *MerchantSettlementPlanStatus   `db:"point_settlement_plan_status"`
}

// MerchantSalePayoutObservation distinguishes the schedule from current FC observations.
// A nil observation is not proof of payment; conflicts must remain visible.
type MerchantSalePayoutObservation struct {
	Sequence             int                                 `json:"sequence"`
	AmountMinor          uint64                              `json:"amount_minor"`
	ScheduleStatus       MerchantSettlementInstallmentStatus `json:"schedule_status"`
	ObservedPayoutStatus *string                             `json:"observed_payout_status"`
	ObservedAt           *time.Time                          `json:"observed_at"`
	EvidenceConflict     bool                                `json:"evidence_conflict"`
}
