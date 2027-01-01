package customerrs

import (
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/pagination"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	corepagination "github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/customeraccountuc"
)

func toListActiveContractsInput(c *gin.Context) (customeraccountuc.ListActiveContractsInput, bool) {
	const op = "customerrs.toListActiveContractsInput"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authentication context is missing", op),
		))
		return customeraccountuc.ListActiveContractsInput{}, false
	}

	page, ok := pagination.ParseKeyset(c)
	if !ok {
		return customeraccountuc.ListActiveContractsInput{}, false
	}

	page.Order = corepagination.OrderDesc

	return customeraccountuc.ListActiveContractsInput{
		ExternalSubjectID: authCtx.SubjectID.AsExternalSubjectID(),
		Page:              page,
	}, true
}

type financingPlanResponse struct {
	Code                   string `json:"code" example:"pay_in_4_upfront"`
	InstallmentCount       int    `json:"installment_count" example:"4"`
	Version                int    `json:"version,omitempty" example:"1"`
	InitialPaymentRequired *bool  `json:"initial_payment_required,omitempty" example:"true"`
}

type contractResponse struct {
	ID                   uuid.UUID               `json:"id" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6" format:"uuid"`
	MerchantProfileID    model.MerchantProfileID `json:"merchant_profile_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	MerchantOutletID     *model.MerchantOutletID `json:"merchant_outlet_id,omitempty" format:"uuid"`
	RequestedAmountMinor uint64                  `json:"requested_amount_minor" example:"150000000"`
	Currency             model.Currency          `json:"currency" example:"IRR"`
	CreditKind           model.CreditKind        `json:"credit_kind" enums:"pay_in_installments,pay_next_month"`
	FinancingPlan        *financingPlanResponse  `json:"financing_plan,omitempty"`
	InstallmentCount     int                     `json:"installment_count" example:"4"`
	Status               model.ContractStatus    `json:"status" example:"active" enums:"active,canceling"`
	CreatedAt            time.Time               `json:"created_at" example:"2026-08-09T12:00:00Z"`
}

func toActiveContractsKeysetPage(output customeraccountuc.ListActiveContractsOutput) corepagination.KeysetPage[contractResponse] {
	items := make([]contractResponse, 0, len(output.Contracts))
	for _, item := range output.Contracts {
		items = append(items, contractResponse{
			ID:                   item.ID.UUID(),
			MerchantProfileID:    item.MerchantProfileID,
			MerchantOutletID:     item.MerchantOutletID,
			RequestedAmountMinor: item.RequestedAmountMinor,
			Currency:             item.Currency,
			CreditKind:           item.CreditKind,
			FinancingPlan:        financingPlanFromContract(item.FinancingPlan),
			InstallmentCount:     item.InstallmentCount,
			Status:               item.Status,
			CreatedAt:            item.CreatedAt,
		})
	}

	return corepagination.KeysetPage[contractResponse]{
		Data: items,
		Meta: output.Page,
	}
}

func toListPaymentsInput(c *gin.Context) (customeraccountuc.ListPaymentsInput, bool) {
	const op = "customerrs.toListPaymentsInput"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authentication context is missing", op),
		))
		return customeraccountuc.ListPaymentsInput{}, false
	}

	page, ok := pagination.ParseKeyset(c)
	if !ok {
		return customeraccountuc.ListPaymentsInput{}, false
	}

	page.Order = corepagination.OrderDesc

	return customeraccountuc.ListPaymentsInput{
		ExternalSubjectID: authCtx.SubjectID.AsExternalSubjectID(),
		Page:              page,
	}, true
}

type paymentResponse struct {
	RecordType    model.PaymentHistoryRecordType `json:"record_type" enums:"payment_attempt,collection_settlement"`
	CollectionID  *uuid.UUID                     `json:"collection_id,omitempty" format:"uuid"`
	ReceiptID     *uuid.UUID                     `json:"receipt_id,omitempty" format:"uuid"`
	ID            uuid.UUID                      `json:"id" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6" format:"uuid"`
	ContractID    model.ContractID               `json:"contract_id" example:"7c9e6679-7425-40de-944b-e07fc1f90ae7" format:"uuid"`
	InstallmentID model.InstallmentID            `json:"installment_id" example:"0a1b2c3d-4e5f-6789-abcd-ef0123456789" format:"uuid"`
	AmountMinor   uint64                         `json:"amount_minor" example:"25000000"`
	Currency      model.Currency                 `json:"currency" example:"IRR"`
	Status        publicPaymentStatus            `json:"status" example:"succeeded" enums:"succeeded,failed,canceled"`
	Purpose       publicPaymentPurpose           `json:"purpose" example:"installment" enums:"first_installment,installment"`
	CreatedAt     time.Time                      `json:"created_at" example:"2026-08-09T12:00:00Z"`
	CompletedAt   *time.Time                     `json:"completed_at,omitempty" example:"2026-08-09T12:05:00Z"`
}

func toPaymentsKeysetPage(
	output customeraccountuc.ListPaymentsOutput,
) (corepagination.KeysetPage[paymentResponse], error) {
	items := make([]paymentResponse, 0, len(output.Payments))
	for _, item := range output.Payments {
		status, err := toPublicStatus(item.Status)
		if err != nil {
			return corepagination.KeysetPage[paymentResponse]{}, err
		}

		purpose, err := toPublicPurpose(item.Purpose)
		if err != nil {
			return corepagination.KeysetPage[paymentResponse]{}, err
		}

		items = append(items, paymentResponse{
			RecordType:    item.RecordType,
			CollectionID:  item.CollectionID,
			ReceiptID:     item.ReceiptID,
			ID:            item.ID,
			ContractID:    item.ContractID,
			InstallmentID: item.InstallmentID,
			AmountMinor:   item.AmountMinor,
			Currency:      item.Currency,
			Status:        status,
			Purpose:       purpose,
			CreatedAt:     item.CreatedAt,
			CompletedAt:   item.CompletedAt,
		})
	}

	return corepagination.KeysetPage[paymentResponse]{
		Data: items,
		Meta: output.Page,
	}, nil
}

func toPublicStatus(state model.PaymentAttemptState) (publicPaymentStatus, error) {
	const op = "customerrs.toPublicStatus"

	switch state {
	case model.SucceededPaymentAttemptState:
		return publicStatusSucceeded, nil

	case model.FailedPaymentAttemptState:
		return publicStatusFailed, nil

	case model.CanceledPaymentAttemptState:
		return publicStatusCanceled, nil

	default:
		return "", cerr.InternalError(fmt.Errorf(
			"%s: unexpected payment attempt state for public history: %s", op, state,
		))
	}
}

func toPublicPurpose(purpose model.FinancialCorePaymentPurpose) (publicPaymentPurpose, error) {
	const op = "customerrs.toPublicPurpose"

	switch purpose {
	case model.CheckoutFirstInstallmentFinancialCorePaymentPurpose:
		return publicPurposeFirstInstallment, nil

	case model.InstallmentRepaymentFinancialCorePaymentPurpose:
		return publicPurposeInstallment, nil

	default:
		return "", cerr.InternalError(fmt.Errorf(
			"%s: unexpected payment attempt purpose for public history: %s", op, purpose,
		))
	}
}

func toListUnpaidInstallmentsInput(c *gin.Context) (customeraccountuc.ListUnpaidInstallmentsInput, bool) {
	const op = "customerrs.toListUnpaidInstallmentsInput"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authentication context is missing", op),
		))
		return customeraccountuc.ListUnpaidInstallmentsInput{}, false
	}

	page, ok := pagination.ParseKeysetByDueAt(c)
	if !ok {
		return customeraccountuc.ListUnpaidInstallmentsInput{}, false
	}

	page.Order = corepagination.OrderAsc

	return customeraccountuc.ListUnpaidInstallmentsInput{
		ExternalSubjectID: authCtx.SubjectID.AsExternalSubjectID(),
		Page:              page,
	}, true
}

type unpaidInstallmentResponse struct {
	CustomerPayableAmountMinor *uint64 `json:"customer_payable_amount_minor" extensions:"x-nullable"`

	ID                   uuid.UUID               `json:"id" example:"0a1b2c3d-4e5f-6789-abcd-ef0123456789" format:"uuid"`
	ContractID           model.ContractID        `json:"contract_id" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6" format:"uuid"`
	MerchantProfileID    model.MerchantProfileID `json:"merchant_profile_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	MerchantOutletID     *model.MerchantOutletID `json:"merchant_outlet_id,omitempty" format:"uuid"`
	InstallmentOrder     int                     `json:"installment_order" example:"2"`
	PrincipalAmountMinor uint64                  `json:"principal_amount_minor" example:"25000000"`
	TotalAmountMinor     uint64                  `json:"total_amount_minor" example:"25000000"`
	LateFeeAmountMinor   uint64                  `json:"late_fee_amount_minor" example:"0"`
	Currency             model.Currency          `json:"currency" example:"IRR"`
	DueAt                time.Time               `json:"due_at" example:"2026-09-09T12:00:00Z"`
	GracePeriodDays      uint                    `json:"grace_period_days" example:"4"`
	Status               model.InstallmentStatus `json:"status" example:"due" enums:"scheduled,due,overdue"`
	PaidAt               *time.Time              `json:"paid_at,omitempty"`
	HasPendingPayment    bool                    `json:"has_pending_payment"`
}

type repaymentDueInstallmentResponse struct {
	CustomerPayableAmountMinor *uint64 `json:"customer_payable_amount_minor" extensions:"x-nullable"`

	ID                uuid.UUID               `json:"id" format:"uuid"`
	ContractID        uuid.UUID               `json:"contract_id" format:"uuid"`
	InstallmentOrder  int                     `json:"installment_order"`
	TotalAmountMinor  uint64                  `json:"total_amount_minor"`
	Currency          model.Currency          `json:"currency"`
	DueAt             time.Time               `json:"due_at"`
	Status            model.InstallmentStatus `json:"status"`
	HasPendingPayment bool                    `json:"has_pending_payment"`
}

type repaymentNextPayableResponse struct {
	OutstandingAmountMinor uint64                  `json:"outstanding_amount_minor"`
	PaymentBlockReason     string                  `json:"payment_block_reason,omitempty"`
	InstallmentID          uuid.UUID               `json:"installment_id" format:"uuid"`
	ContractID             uuid.UUID               `json:"contract_id" format:"uuid"`
	InstallmentOrder       int                     `json:"installment_order"`
	PayableAmountMinor     uint64                  `json:"payable_amount_minor"`
	Currency               model.Currency          `json:"currency"`
	DueAt                  time.Time               `json:"due_at"`
	Status                 model.InstallmentStatus `json:"status"`
	HasPendingPayment      bool                    `json:"has_pending_payment"`
	PayableAmountKnown     bool                    `json:"payable_amount_known"`
}

type repaymentSummaryResponse struct {
	DueInstallments         []repaymentDueInstallmentResponse `json:"due_installments"`
	DueCount                int                               `json:"due_count"`
	UnpaidCount             int                               `json:"unpaid_count"`
	NextPayable             *repaymentNextPayableResponse     `json:"next_payable"`
	NextPayableInstallments []repaymentNextPayableResponse    `json:"next_payable_installments"`
	HasPendingPayment       bool                              `json:"has_pending_payment"`
}

type unpaidInstallmentsListData struct {
	Installments []unpaidInstallmentResponse `json:"installments"`
	Repayment    repaymentSummaryResponse    `json:"repayment"`
}

func toUnpaidInstallmentsListData(
	output customeraccountuc.ListUnpaidInstallmentsOutput,
) unpaidInstallmentsListData {
	items := make([]unpaidInstallmentResponse, 0, len(output.Installments))
	for _, item := range output.Installments {
		items = append(items, unpaidInstallmentResponse{
			CustomerPayableAmountMinor: item.CustomerPayableAmountMinor,
			ID:                         item.ID.UUID(),
			ContractID:                 item.ContractID,
			MerchantProfileID:          item.MerchantProfileID,
			MerchantOutletID:           item.MerchantOutletID,
			InstallmentOrder:           item.InstallmentOrder,
			PrincipalAmountMinor:       item.PrincipalAmountMinor,
			TotalAmountMinor:           item.TotalAmountMinor,
			LateFeeAmountMinor:         item.LateFeeAmountMinor,
			Currency:                   item.Currency,
			DueAt:                      item.DueAt,
			GracePeriodDays:            item.GracePeriodDays,
			Status:                     item.Status,
			PaidAt:                     item.PaidAt,
			HasPendingPayment:          item.HasPendingPayment,
		})
	}

	dueItems := make([]repaymentDueInstallmentResponse, 0, len(output.Repayment.DueInstallments))
	for _, item := range output.Repayment.DueInstallments {
		dueItems = append(dueItems, repaymentDueInstallmentResponse{
			CustomerPayableAmountMinor: item.CustomerPayableAmountMinor,
			ID:                         item.ID.UUID(),
			ContractID:                 item.ContractID.UUID(),
			InstallmentOrder:           item.InstallmentOrder,
			TotalAmountMinor:           item.TotalAmountMinor,
			Currency:                   item.Currency,
			DueAt:                      item.DueAt.UTC(),
			Status:                     item.Status,
			HasPendingPayment:          item.HasPendingPayment,
		})
	}

	var nextPayable *repaymentNextPayableResponse
	if output.Repayment.NextPayable != nil {
		next := toRepaymentNextPayable(*output.Repayment.NextPayable)
		nextPayable = &next
	}
	nextPayableInstallments := make([]repaymentNextPayableResponse, 0, len(output.Repayment.NextPayableInstallments))
	for _, candidate := range output.Repayment.NextPayableInstallments {
		nextPayableInstallments = append(nextPayableInstallments, toRepaymentNextPayable(candidate))
	}

	return unpaidInstallmentsListData{
		Installments: items,
		Repayment: repaymentSummaryResponse{
			DueInstallments:         dueItems,
			DueCount:                output.Repayment.DueCount,
			UnpaidCount:             output.Repayment.UnpaidCount,
			NextPayable:             nextPayable,
			NextPayableInstallments: nextPayableInstallments,
			HasPendingPayment:       output.Repayment.HasPendingPayment,
		},
	}
}

func toRepaymentNextPayable(np customeraccountuc.RepaymentNextPayable) repaymentNextPayableResponse {
	return repaymentNextPayableResponse{
		InstallmentID:          np.InstallmentID.UUID(),
		ContractID:             np.ContractID.UUID(),
		InstallmentOrder:       np.InstallmentOrder,
		PayableAmountMinor:     np.PayableAmountMinor,
		Currency:               np.Currency,
		DueAt:                  np.DueAt.UTC(),
		Status:                 np.Status,
		HasPendingPayment:      np.HasPendingPayment,
		PayableAmountKnown:     np.PayableAmountKnown,
		OutstandingAmountMinor: np.OutstandingAmountMinor,
		PaymentBlockReason:     np.PaymentBlockReason,
	}
}

func toGetContractInstallmentsInput(c *gin.Context) (customeraccountuc.GetContractInstallmentsInput, bool) {
	const op = "customerrs.toGetContractInstallmentsInput"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authentication context is missing", op)))
		return customeraccountuc.GetContractInstallmentsInput{}, false
	}

	contractID, err := model.ParseContractID(c.Param("contract_id"))
	if err != nil || contractID.IsZero() {
		serdser.SerValidationErr(c, "contract_id", "validation.contract_id_invalid")
		return customeraccountuc.GetContractInstallmentsInput{}, false
	}

	return customeraccountuc.GetContractInstallmentsInput{
		ExternalSubjectID: authCtx.SubjectID.AsExternalSubjectID(),
		ContractID:        contractID,
	}, true
}

type contractInstallmentResponse struct {
	ID               uuid.UUID               `json:"id" example:"0a1b2c3d-4e5f-6789-abcd-ef0123456789" format:"uuid"`
	InstallmentOrder int                     `json:"installment_order" example:"1"`
	TotalAmountMinor uint64                  `json:"total_amount_minor" example:"75000000"`
	Currency         model.Currency          `json:"currency" example:"IRR"`
	DueAt            time.Time               `json:"due_at" example:"2026-08-09T12:00:00Z"`
	Status           model.InstallmentStatus `json:"status" example:"paid"`
	PaidAt           *time.Time              `json:"paid_at,omitempty" example:"2026-08-09T12:05:00Z"`
}

type nextPayableInstallmentResponse struct {
	ID                 uuid.UUID               `json:"id" example:"1b2c3d4e-5f67-8901-bcde-f01234567890" format:"uuid"`
	InstallmentOrder   int                     `json:"installment_order" example:"2"`
	PayableAmountMinor uint64                  `json:"payable_amount_minor" example:"25000000"`
	Currency           model.Currency          `json:"currency" example:"IRR"`
	DueAt              time.Time               `json:"due_at" example:"2026-09-09T12:00:00Z"`
	Status             model.InstallmentStatus `json:"status" example:"due"`
}

type getResponse struct {
	ContractID             model.ContractID                `json:"contract_id" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6" format:"uuid"`
	RequestedAmountMinor   uint64                          `json:"requested_amount_minor" example:"150000000"`
	Currency               model.Currency                  `json:"currency" example:"IRR"`
	CreditKind             model.CreditKind                `json:"credit_kind" enums:"pay_in_installments,pay_next_month"`
	FinancingPlan          *financingPlanResponse          `json:"financing_plan,omitempty"`
	InstallmentCount       int                             `json:"installment_count" example:"4"`
	Status                 model.ContractStatus            `json:"status" example:"active" enums:"active,canceling"`
	CreatedAt              time.Time                       `json:"created_at" example:"2026-08-09T12:00:00Z"`
	NextPayableInstallment *nextPayableInstallmentResponse `json:"next_payable_installment,omitempty"`
	Installments           []contractInstallmentResponse   `json:"installments"`
}

func toGetResponse(output customeraccountuc.GetContractInstallmentsOutput) getResponse {
	installments := make([]contractInstallmentResponse, 0, len(output.Installments))
	for _, item := range output.Installments {
		installments = append(installments, contractInstallmentResponse{
			ID:               item.ID.UUID(),
			InstallmentOrder: item.InstallmentOrder,
			TotalAmountMinor: item.TotalAmountMinor,
			Currency:         item.Currency,
			DueAt:            item.DueAt,
			Status:           item.Status,
			PaidAt:           item.PaidAt,
		})
	}

	var nextPayable *nextPayableInstallmentResponse
	if output.NextPayable != nil {
		nextPayable = &nextPayableInstallmentResponse{
			ID:                 output.NextPayable.ID.UUID(),
			InstallmentOrder:   output.NextPayable.InstallmentOrder,
			PayableAmountMinor: output.NextPayable.PayableAmountMinor,
			Currency:           output.NextPayable.Currency,
			DueAt:              output.NextPayable.DueAt,
			Status:             output.NextPayable.Status,
		}
	}

	return getResponse{
		ContractID:             output.ContractID,
		RequestedAmountMinor:   output.RequestedAmountMinor,
		Currency:               output.Currency,
		CreditKind:             output.CreditKind,
		FinancingPlan:          financingPlanFromContract(output.FinancingPlan),
		InstallmentCount:       output.InstallmentCount,
		Status:                 output.Status,
		CreatedAt:              output.CreatedAt,
		NextPayableInstallment: nextPayable,
		Installments:           installments,
	}
}

func financingPlanFromContract(plan model.FinancingPlanPresentation) *financingPlanResponse {
	if plan.Code == "" {
		return nil
	}

	out := &financingPlanResponse{
		Code:             plan.Code,
		InstallmentCount: plan.InstallmentCount,
		Version:          plan.Version,
	}
	if plan.Version > 0 {
		out.InitialPaymentRequired = &plan.InitialPaymentRequired
	}

	return out
}
