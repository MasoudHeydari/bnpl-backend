package merchantsettlementrs

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
)

func parseContractID(c *gin.Context) (model.ContractID, bool) {
	contractID, err := model.ParseContractID(c.Param("contract_id"))
	if err != nil || contractID.IsZero() {
		serdser.SerValidationErr(c, "contract_id", "validation.contract_id_invalid")

		return model.ContractID{}, false
	}

	return contractID, true
}

func merchantIDFromContext(c *gin.Context) (model.ExternalMerchantID, bool) {
	const op = "merchantsettlementrs.merchantIDFromContext"

	workspace, ok := permission.MerchantWorkspaceFromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: merchant workspace is missing", op)))

		return model.ExternalMerchantID{}, false
	}

	return workspace.MerchantID, true
}

// adminCommissionResponse is the full operator view of a merchant commission.
type adminCommissionResponse struct {
	ID                       model.MerchantCommissionID     `json:"id" format:"uuid" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6"`
	ContractID               model.ContractID               `json:"contract_id" format:"uuid" example:"7c9e6679-7425-40de-944b-e07fc1f90ae7"`
	MerchantProfileID        model.MerchantProfileID        `json:"merchant_profile_id" format:"uuid" example:"1b4e28ba-2fa1-11d2-883f-0016d3cca427"`
	PurchaseChannel          model.PurchaseChannel          `json:"purchase_channel" example:"online"`
	FinancingPlanCode        string                         `json:"financing_plan_code,omitempty" example:"PAY_IN_4"`
	GrossPurchaseAmountMinor uint64                         `json:"gross_purchase_amount_minor" example:"100000000"`
	CommissionRateBPS        int                            `json:"commission_rate_bps" example:"250"`
	CommissionAmountMinor    uint64                         `json:"commission_amount_minor" example:"2500000"`
	Currency                 model.Currency                 `json:"currency" example:"IRR"`
	PolicyID                 string                         `json:"policy_id" example:"merchant-commission-default"`
	PolicyVersion            string                         `json:"policy_version" example:"1"`
	AgreementID              *model.AgreementID             `json:"agreement_id,omitempty" format:"uuid"`
	Status                   model.MerchantCommissionStatus `json:"status" example:"assessed"`
	ActivationRecognizedAt   time.Time                      `json:"activation_recognized_at" example:"2026-08-09T12:00:00Z"`
	Metadata                 json.RawMessage                `json:"metadata" swaggertype:"object"`
	CreatedAt                time.Time                      `json:"created_at" example:"2026-08-09T12:00:00Z"`
	UpdatedAt                time.Time                      `json:"updated_at" example:"2026-08-09T12:00:00Z"`
}

func toAdminCommissionResponse(commission model.MerchantCommission) adminCommissionResponse {
	return adminCommissionResponse{
		ID:                       commission.ID,
		ContractID:               commission.ContractID,
		MerchantProfileID:        commission.MerchantProfileID,
		PurchaseChannel:          commission.PurchaseChannel,
		FinancingPlanCode:        commission.FinancingPlanCode,
		GrossPurchaseAmountMinor: commission.GrossPurchaseAmountMinor,
		CommissionRateBPS:        commission.CommissionRateBPS,
		CommissionAmountMinor:    commission.CommissionAmountMinor,
		Currency:                 commission.Currency,
		PolicyID:                 commission.PolicyID,
		PolicyVersion:            commission.PolicyVersion,
		AgreementID:              commission.AgreementID,
		Status:                   commission.Status,
		ActivationRecognizedAt:   commission.ActivationRecognizedAt,
		Metadata:                 normalizeMetadata(commission.Metadata),
		CreatedAt:                commission.CreatedAt,
		UpdatedAt:                commission.UpdatedAt,
	}
}

// merchantCommissionResponse is the merchant-facing commission view. Policy
// identity, internal merchant profile id, and evidence metadata are omitted.
type merchantCommissionResponse struct {
	ID                       model.MerchantCommissionID     `json:"id" format:"uuid" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6"`
	ContractID               model.ContractID               `json:"contract_id" format:"uuid" example:"7c9e6679-7425-40de-944b-e07fc1f90ae7"`
	PurchaseChannel          model.PurchaseChannel          `json:"purchase_channel" example:"online"`
	FinancingPlanCode        string                         `json:"financing_plan_code,omitempty" example:"PAY_IN_4"`
	GrossPurchaseAmountMinor uint64                         `json:"gross_purchase_amount_minor" example:"100000000"`
	CommissionRateBPS        int                            `json:"commission_rate_bps" example:"250"`
	CommissionAmountMinor    uint64                         `json:"commission_amount_minor" example:"2500000"`
	Currency                 model.Currency                 `json:"currency" example:"IRR"`
	AgreementID              *model.AgreementID             `json:"agreement_id,omitempty" format:"uuid"`
	Status                   model.MerchantCommissionStatus `json:"status" example:"assessed"`
	ActivationRecognizedAt   time.Time                      `json:"activation_recognized_at" example:"2026-08-09T12:00:00Z"`
	CreatedAt                time.Time                      `json:"created_at" example:"2026-08-09T12:00:00Z"`
	UpdatedAt                time.Time                      `json:"updated_at" example:"2026-08-09T12:00:00Z"`
}

func toMerchantCommissionResponse(commission model.MerchantCommission) merchantCommissionResponse {
	return merchantCommissionResponse{
		ID:                       commission.ID,
		ContractID:               commission.ContractID,
		PurchaseChannel:          commission.PurchaseChannel,
		FinancingPlanCode:        commission.FinancingPlanCode,
		GrossPurchaseAmountMinor: commission.GrossPurchaseAmountMinor,
		CommissionRateBPS:        commission.CommissionRateBPS,
		CommissionAmountMinor:    commission.CommissionAmountMinor,
		Currency:                 commission.Currency,
		AgreementID:              commission.AgreementID,
		Status:                   commission.Status,
		ActivationRecognizedAt:   commission.ActivationRecognizedAt,
		CreatedAt:                commission.CreatedAt,
		UpdatedAt:                commission.UpdatedAt,
	}
}

// adminSettlementInstallmentResponse is the full operator view of one
// settlement installment, including payout claim and Financial Core evidence.
type adminSettlementInstallmentResponse struct {
	ID                               model.MerchantSettlementInstallmentID     `json:"id" format:"uuid" example:"9b2e28ba-2fa1-11d2-883f-0016d3cca427"`
	PlanID                           model.MerchantSettlementPlanID            `json:"settlement_plan_id" format:"uuid" example:"5a1e28ba-2fa1-11d2-883f-0016d3cca427"`
	Sequence                         int                                       `json:"sequence" example:"1"`
	ShareBPS                         int                                       `json:"share_bps" example:"5000"`
	AmountMinor                      uint64                                    `json:"amount_minor" example:"48750000"`
	DueAt                            time.Time                                 `json:"due_at" example:"2026-08-12T20:30:00Z"`
	Status                           model.MerchantSettlementInstallmentStatus `json:"status" example:"pending"`
	ClaimOwner                       *string                                   `json:"claim_owner_id,omitempty"`
	ClaimUntil                       *time.Time                                `json:"claim_expires_at,omitempty"`
	IdempotencyKey                   string                                    `json:"idempotency_key"`
	FinancialSettlementInstructionID *string                                   `json:"financial_settlement_instruction_id,omitempty"`
	FinancialSettlementAttemptID     *string                                   `json:"financial_settlement_attempt_id,omitempty"`
	FinancialSettlementAllocationID  *string                                   `json:"financial_settlement_allocation_id,omitempty"`
	PayoutStatus                     string                                    `json:"payout_status" example:"processing"`
	PayoutStatusChangedAt            *time.Time                                `json:"payout_status_changed_at,omitempty"`
	PayoutNeedsReview                bool                                      `json:"payout_review_required"`
	PayoutStatusHistory              json.RawMessage                           `json:"payout_status_history,omitempty" swaggertype:"array,object"`

	LastErrorCode *string         `json:"last_error_code,omitempty"`
	SucceededAt   *time.Time      `json:"succeeded_at,omitempty"`
	Metadata      json.RawMessage `json:"metadata" swaggertype:"object"`
	CreatedAt     time.Time       `json:"created_at" example:"2026-08-09T12:00:00Z"`
	UpdatedAt     time.Time       `json:"updated_at" example:"2026-08-09T12:00:00Z"`
}

// adminSettlementPlanResponse is the full operator view of a settlement plan
// with its installments. Installments is always an array, never null.
type adminSettlementPlanResponse struct {
	ID                       model.MerchantSettlementPlanID       `json:"id" format:"uuid" example:"5a1e28ba-2fa1-11d2-883f-0016d3cca427"`
	ContractID               model.ContractID                     `json:"contract_id" format:"uuid" example:"7c9e6679-7425-40de-944b-e07fc1f90ae7"`
	MerchantCommissionID     model.MerchantCommissionID           `json:"merchant_commission_id" format:"uuid" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6"`
	MerchantProfileID        model.MerchantProfileID              `json:"merchant_profile_id" format:"uuid" example:"1b4e28ba-2fa1-11d2-883f-0016d3cca427"`
	GrossPurchaseAmountMinor uint64                               `json:"gross_purchase_amount_minor" example:"100000000"`
	CommissionAmountMinor    uint64                               `json:"commission_amount_minor" example:"2500000"`
	NetSettlementAmountMinor uint64                               `json:"net_settlement_amount_minor" example:"97500000"`
	Currency                 model.Currency                       `json:"currency" example:"IRR"`
	PolicyID                 string                               `json:"policy_id" example:"merchant-settlement-default"`
	PolicyVersion            string                               `json:"policy_version" example:"1"`
	AgreementID              *model.AgreementID                   `json:"agreement_id,omitempty" format:"uuid"`
	Status                   model.MerchantSettlementPlanStatus   `json:"status" example:"pending"`
	ContractStatus           model.ContractStatus                 `json:"contract_status" example:"active"`
	Payout                   settlementPayoutResponse             `json:"payout"`
	ActivationRecognizedAt   time.Time                            `json:"activation_recognized_at" example:"2026-08-09T12:00:00Z"`
	RevisedFinancialTerms    *settlementRevisionResponse          `json:"revised_financial_terms,omitempty"`
	Recovery                 settlementRecoveryResponse           `json:"recovery"`
	RecoverableAmountMinor   uint64                               `json:"recoverable_amount_minor" example:"0"`
	Metadata                 json.RawMessage                      `json:"metadata" swaggertype:"object"`
	CreatedAt                time.Time                            `json:"created_at" example:"2026-08-09T12:00:00Z"`
	UpdatedAt                time.Time                            `json:"updated_at" example:"2026-08-09T12:00:00Z"`
	Installments             []adminSettlementInstallmentResponse `json:"installments"`
}

func toAdminSettlementPlanResponse(view merchantsettlementuc.SettlementPlanView) adminSettlementPlanResponse {
	plan := view.Plan
	installments := make([]adminSettlementInstallmentResponse, 0, len(view.Installments))

	for _, item := range view.Installments {
		payout := merchantsettlementuc.CurrentInstallmentPayout(item)
		installments = append(installments, adminSettlementInstallmentResponse{
			ID:                               item.ID,
			PlanID:                           item.PlanID,
			Sequence:                         item.Sequence,
			ShareBPS:                         item.ShareBPS,
			AmountMinor:                      item.AmountMinor,
			DueAt:                            item.DueAt,
			Status:                           item.Status,
			ClaimOwner:                       item.ClaimOwner,
			ClaimUntil:                       item.ClaimUntil,
			IdempotencyKey:                   item.IdempotencyKey,
			FinancialSettlementInstructionID: item.FinancialSettlementInstructionID,
			FinancialSettlementAttemptID:     item.FinancialSettlementAttemptID,
			FinancialSettlementAllocationID:  item.FinancialSettlementAllocationID,
			PayoutStatus:                     payout.Status,
			PayoutStatusChangedAt:            payout.ChangedAt,
			PayoutNeedsReview:                payout.NeedsReview,
			PayoutStatusHistory:              item.PayoutStatusHistory,
			LastErrorCode:                    item.LastErrorCode,
			SucceededAt:                      item.SucceededAt,
			Metadata:                         normalizeMetadata(item.Metadata),
			CreatedAt:                        item.CreatedAt,
			UpdatedAt:                        item.UpdatedAt,
		})
	}

	return adminSettlementPlanResponse{
		ID:                       plan.ID,
		ContractID:               plan.ContractID,
		MerchantCommissionID:     plan.MerchantCommissionID,
		MerchantProfileID:        plan.MerchantProfileID,
		GrossPurchaseAmountMinor: plan.GrossPurchaseAmountMinor,
		CommissionAmountMinor:    plan.CommissionAmountMinor,
		NetSettlementAmountMinor: plan.NetSettlementAmountMinor,
		Currency:                 plan.Currency,
		PolicyID:                 plan.PolicyID,
		PolicyVersion:            plan.PolicyVersion,
		AgreementID:              plan.AgreementID,
		Status:                   plan.Status,
		ContractStatus:           view.ContractStatus,
		Payout:                   toSettlementPayoutResponse(view.Payout),
		ActivationRecognizedAt:   plan.ActivationRecognizedAt,
		RevisedFinancialTerms:    toSettlementRevisionResponse(view.Adjustments.Latest),
		Recovery:                 toSettlementRecoveryResponse(view.Adjustments),
		RecoverableAmountMinor:   plan.RecoverableAmountMinor,
		Metadata:                 normalizeMetadata(plan.Metadata),
		CreatedAt:                plan.CreatedAt,
		UpdatedAt:                plan.UpdatedAt,
		Installments:             installments,
	}
}

// merchantSettlementInstallmentResponse is the merchant-facing installment
// view. Worker claim state, idempotency key, Financial Core identifiers, error
// codes, and metadata are omitted.
type merchantSettlementInstallmentResponse struct {
	ID                    model.MerchantSettlementInstallmentID     `json:"id" format:"uuid" example:"9b2e28ba-2fa1-11d2-883f-0016d3cca427"`
	Sequence              int                                       `json:"sequence" example:"1"`
	ShareBPS              int                                       `json:"share_bps" example:"5000"`
	AmountMinor           uint64                                    `json:"amount_minor" example:"48750000"`
	DueAt                 time.Time                                 `json:"due_at" example:"2026-08-12T20:30:00Z"`
	Status                model.MerchantSettlementInstallmentStatus `json:"status" example:"pending"`
	SucceededAt           *time.Time                                `json:"succeeded_at,omitempty"`
	PayoutStatus          string                                    `json:"payout_status" example:"processing"`
	PayoutStatusChangedAt *time.Time                                `json:"payout_status_changed_at,omitempty"`
	PayoutNeedsReview     bool                                      `json:"payout_review_required"`
}

// merchantSettlementPlanResponse is the merchant-facing settlement plan view.
// Installments is always an array, never null.
type merchantSettlementPlanResponse struct {
	ID                       model.MerchantSettlementPlanID          `json:"id" format:"uuid" example:"5a1e28ba-2fa1-11d2-883f-0016d3cca427"`
	ContractID               model.ContractID                        `json:"contract_id" format:"uuid" example:"7c9e6679-7425-40de-944b-e07fc1f90ae7"`
	MerchantCommissionID     model.MerchantCommissionID              `json:"merchant_commission_id" format:"uuid" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6"`
	GrossPurchaseAmountMinor uint64                                  `json:"gross_purchase_amount_minor" example:"100000000"`
	CommissionAmountMinor    uint64                                  `json:"commission_amount_minor" example:"2500000"`
	NetSettlementAmountMinor uint64                                  `json:"net_settlement_amount_minor" example:"97500000"`
	Currency                 model.Currency                          `json:"currency" example:"IRR"`
	AgreementID              *model.AgreementID                      `json:"agreement_id,omitempty" format:"uuid"`
	Status                   model.MerchantSettlementPlanStatus      `json:"status" example:"pending"`
	ContractStatus           model.ContractStatus                    `json:"contract_status" example:"active"`
	Payout                   settlementPayoutResponse                `json:"payout"`
	ActivationRecognizedAt   time.Time                               `json:"activation_recognized_at" example:"2026-08-09T12:00:00Z"`
	RevisedFinancialTerms    *settlementRevisionResponse             `json:"revised_financial_terms,omitempty"`
	Recovery                 settlementRecoveryResponse              `json:"recovery"`
	RecoverableAmountMinor   uint64                                  `json:"recoverable_amount_minor" example:"0"`
	CreatedAt                time.Time                               `json:"created_at" example:"2026-08-09T12:00:00Z"`
	UpdatedAt                time.Time                               `json:"updated_at" example:"2026-08-09T12:00:00Z"`
	Installments             []merchantSettlementInstallmentResponse `json:"installments"`
}

func toMerchantSettlementPlanResponse(view merchantsettlementuc.SettlementPlanView) merchantSettlementPlanResponse {
	plan := view.Plan
	installments := make([]merchantSettlementInstallmentResponse, 0, len(view.Installments))

	for _, item := range view.Installments {
		payout := merchantsettlementuc.CurrentInstallmentPayout(item)
		installments = append(installments, merchantSettlementInstallmentResponse{
			ID:                    item.ID,
			Sequence:              item.Sequence,
			ShareBPS:              item.ShareBPS,
			AmountMinor:           item.AmountMinor,
			DueAt:                 item.DueAt,
			Status:                item.Status,
			SucceededAt:           item.SucceededAt,
			PayoutStatus:          payout.Status,
			PayoutStatusChangedAt: payout.ChangedAt,
			PayoutNeedsReview:     payout.NeedsReview,
		})
	}

	return merchantSettlementPlanResponse{
		ID:                       plan.ID,
		ContractID:               plan.ContractID,
		MerchantCommissionID:     plan.MerchantCommissionID,
		GrossPurchaseAmountMinor: plan.GrossPurchaseAmountMinor,
		CommissionAmountMinor:    plan.CommissionAmountMinor,
		NetSettlementAmountMinor: plan.NetSettlementAmountMinor,
		Currency:                 plan.Currency,
		AgreementID:              plan.AgreementID,
		Status:                   plan.Status,
		ContractStatus:           view.ContractStatus,
		Payout:                   toSettlementPayoutResponse(view.Payout),
		ActivationRecognizedAt:   plan.ActivationRecognizedAt,
		RevisedFinancialTerms:    toSettlementRevisionResponse(view.Adjustments.Latest),
		Recovery:                 toSettlementRecoveryResponse(view.Adjustments),
		RecoverableAmountMinor:   plan.RecoverableAmountMinor,
		CreatedAt:                plan.CreatedAt,
		UpdatedAt:                plan.UpdatedAt,
		Installments:             installments,
	}
}

// settlementRevisionResponse presents revised economics separately from the original plan.
type settlementRevisionResponse struct {
	GrossAmountMinor         uint64 `json:"gross_amount_minor"`
	CommissionAmountMinor    uint64 `json:"commission_amount_minor"`
	NetAmountMinor           uint64 `json:"net_amount_minor"`
	ManualPayableAmountMinor uint64 `json:"manual_payable_amount_minor"`
}

type settlementPayoutResponse struct {
	AuthoritativelyPaidAmountMinor  uint64 `json:"authoritatively_paid_amount_minor"`
	ScheduledAmountMinor            uint64 `json:"scheduled_amount_minor"`
	UnresolvedAmountMinor           uint64 `json:"unresolved_amount_minor"`
	ResidualPayableAmountMinor      uint64 `json:"residual_payable_amount_minor"`
	HistoricalPaidAmountMinor       uint64 `json:"historical_paid_amount_minor"`
	ReversedAmountMinor             uint64 `json:"reversed_amount_minor"`
	EffectiveRecoverableAmountMinor uint64 `json:"effective_recoverable_amount_minor"`
	// Gross overpayment before confirmed recovery, not a new dispatch authorization.
	GrossOverpaymentAmountMinor              uint64 `json:"gross_overpayment_amount_minor"`
	AllocatedAmountMinor                     uint64 `json:"allocated_amount_minor"`
	UnallocatedAmountMinor                   uint64 `json:"unallocated_amount_minor"`
	AllocationUncertaintyAmountMinor         uint64 `json:"allocation_uncertainty_amount_minor"`
	OutstandingMerchantObligationAmountMinor uint64 `json:"outstanding_merchant_obligation_amount_minor"`
	AlreadyRecoveredAmountMinor              uint64 `json:"already_recovered_amount_minor"`
	NeedsReview                              bool   `json:"needs_review"`
}

func toSettlementPayoutResponse(payout merchantsettlementuc.SettlementPayoutView) settlementPayoutResponse {
	return settlementPayoutResponse{
		AuthoritativelyPaidAmountMinor:           payout.AuthoritativelyPaidAmountMinor,
		ScheduledAmountMinor:                     payout.ScheduledAmountMinor,
		UnresolvedAmountMinor:                    payout.UnresolvedAmountMinor,
		ResidualPayableAmountMinor:               payout.ResidualPayableAmountMinor,
		HistoricalPaidAmountMinor:                payout.HistoricalPaidAmountMinor,
		ReversedAmountMinor:                      payout.ReversedAmountMinor,
		EffectiveRecoverableAmountMinor:          payout.EffectiveRecoverableAmountMinor,
		GrossOverpaymentAmountMinor:              payout.GrossOverpaymentAmountMinor,
		AllocatedAmountMinor:                     payout.AllocatedAmountMinor,
		UnallocatedAmountMinor:                   payout.UnallocatedAmountMinor,
		AllocationUncertaintyAmountMinor:         payout.AllocationUncertaintyAmountMinor,
		OutstandingMerchantObligationAmountMinor: payout.OutstandingMerchantObligationAmountMinor,
		AlreadyRecoveredAmountMinor:              payout.AlreadyRecoveredAmountMinor,
		NeedsReview:                              payout.NeedsReview,
	}
}

type settlementRecoveryResponse struct {
	RequestedAmountMinor       uint64 `json:"requested_amount_minor"`
	AcceptedAmountMinor        uint64 `json:"accepted_amount_minor"`
	SucceededAmountMinor       uint64 `json:"succeeded_amount_minor"`
	OutstandingAmountMinor     uint64 `json:"outstanding_amount_minor"`
	CancellationRequiresReview bool   `json:"cancellation_requires_review"`
}

func toSettlementRevisionResponse(adjustment *model.MerchantSettlementAdjustment) *settlementRevisionResponse {
	if adjustment == nil {
		return nil
	}

	return &settlementRevisionResponse{
		GrossAmountMinor:         adjustment.RevisedGrossAmountMinor,
		CommissionAmountMinor:    adjustment.RevisedCommissionAmountMinor,
		NetAmountMinor:           adjustment.RevisedNetAmountMinor,
		ManualPayableAmountMinor: adjustment.ManualPayableAmountMinor,
	}
}

func toSettlementRecoveryResponse(summary model.MerchantSettlementAdjustmentSummary) settlementRecoveryResponse {
	return settlementRecoveryResponse{
		RequestedAmountMinor:       summary.RequestedAmountMinor,
		AcceptedAmountMinor:        summary.AcceptedAmountMinor,
		SucceededAmountMinor:       summary.SucceededAmountMinor,
		OutstandingAmountMinor:     summary.OutstandingAmountMinor,
		CancellationRequiresReview: summary.CancellationRequiresReview,
	}
}

// normalizeMetadata renders absent metadata as an empty JSON object.
func normalizeMetadata(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}

	return raw
}
