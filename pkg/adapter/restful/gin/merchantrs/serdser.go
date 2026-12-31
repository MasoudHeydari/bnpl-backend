package merchantrs

import (
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/pagination"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	corepagination "github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantuc"
)

func toGetInput(c *gin.Context) (merchantuc.GetProfileInput, bool) {
	const op = "merchantrs.toGetInput"

	workspace, ok := permission.MerchantWorkspaceFromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: merchant workspace is missing", op)))

		return merchantuc.GetProfileInput{}, false
	}

	return merchantuc.GetProfileInput{
		ExternalMerchantID: workspace.MerchantID,
	}, true
}

type profileResponse struct {
	ExternalMerchantID model.ExternalMerchantID `json:"external_merchant_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	// DisplayName is a cached projection of the Merchant Service name, not a source of truth.
	DisplayName      string                  `json:"display_name" example:"Sample Merchant"`
	Status           model.MerchantStatus    `json:"status" example:"active"`
	FundingModels    []model.FundingModel    `json:"funding_models"`
	SettlementModels []model.SettlementModel `json:"settlement_models"`
	Currencies       []model.Currency        `json:"currencies"`
	MaxAmountMinor   uint64                  `json:"max_purchase_amount_minor" example:"500000000"`
	Currency         model.Currency          `json:"currency" example:"IRR"`
	MaxTenureMonths  uint                    `json:"max_tenure_months" example:"12"`
	Jurisdiction     model.Jurisdiction      `json:"jurisdiction" example:"IR"`
	CreatedAt        time.Time               `json:"created_at" example:"2026-01-01T00:00:00Z"`
	UpdatedAt        time.Time               `json:"updated_at" example:"2026-08-09T12:00:00Z"`
}

func toProfileResponse(output merchantuc.GetProfileOutput) profileResponse {
	return profileResponse{
		ExternalMerchantID: output.ExternalMerchantID,
		DisplayName:        output.DisplayName,
		Status:             output.Status,
		FundingModels:      output.FundingModels,
		SettlementModels:   output.SettlementModels,
		Currencies:         output.Currencies,
		MaxAmountMinor:     output.MaxAmountMinor,
		Currency:           output.Currency,
		MaxTenureMonths:    output.MaxTenureMonths,
		Jurisdiction:       output.Jurisdiction,
		CreatedAt:          output.CreatedAt,
		UpdatedAt:          output.UpdatedAt,
	}
}

func toListOutletsInput(c *gin.Context) (merchantuc.ListOutletsInput, bool) {
	const op = "merchantrs.toListOutletsInput"

	workspace, ok := permission.MerchantWorkspaceFromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: merchant workspace is missing", op)))

		return merchantuc.ListOutletsInput{}, false
	}

	mode, ok := parsePaginationMode(c)
	if !ok {
		return merchantuc.ListOutletsInput{}, false
	}

	input := merchantuc.ListOutletsInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		Mode:               mode,
	}

	switch mode {
	case merchantuc.PaginationModePage:
		page, pageOK := pagination.ParseOffset(c)
		if !pageOK {
			return merchantuc.ListOutletsInput{}, false
		}

		page.Order = corepagination.OrderDesc
		page.Sort = corepagination.DefaultSort
		input.Offset = page

	default:
		page, pageOK := pagination.ParseKeyset(c)
		if !pageOK {
			return merchantuc.ListOutletsInput{}, false
		}

		page.Order = corepagination.OrderDesc
		input.Keyset = page
	}

	return input, true
}

func parsePaginationMode(c *gin.Context) (merchantuc.PaginationMode, bool) {
	raw := strings.TrimSpace(c.Query("pagination"))
	if raw == "" {
		return merchantuc.PaginationModeKeyset, true
	}

	mode := merchantuc.PaginationMode(strings.ToLower(raw))
	if !mode.IsValid() {
		serdser.SerValidationErr(c, "pagination", "validation.pagination_mode_invalid")
		return "", false
	}

	return mode, true
}

type outletResponse struct {
	ID       uuid.UUID              `json:"id" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6" format:"uuid"`
	OutletID model.ExternalOutletID `json:"external_outlet_id" example:"6ba7b811-9dad-11d1-80b4-00c04fd430c8" format:"uuid"`
	// DisplayName is a cached projection of the Merchant Service outlet name, not a source of truth.
	DisplayName          string                 `json:"display_name" example:"Tehran Main Store"`
	Presences            []model.OutletPresence `json:"presences"`
	OrderPreparationOnly bool                   `json:"order_preparation_only"`
	Status               model.OutletStatus     `json:"status" example:"active"`
	Jurisdiction         model.Jurisdiction     `json:"jurisdiction" example:"IR"`
	CreatedAt            time.Time              `json:"created_at" example:"2026-01-01T00:00:00Z"`
	UpdatedAt            time.Time              `json:"updated_at" example:"2026-08-09T12:00:00Z"`
}

func toOutletResponses(output merchantuc.ListOutletsOutput) []outletResponse {
	items := make([]outletResponse, 0, len(output.Outlets))
	for _, item := range output.Outlets {
		items = append(items, outletResponse{
			ID:                   item.ID.UUID(),
			OutletID:             item.ExternalOutletID,
			DisplayName:          item.DisplayName,
			Presences:            item.Presences,
			OrderPreparationOnly: item.OrderPreparationOnly,
			Status:               item.Status,
			Jurisdiction:         item.Jurisdiction,
			CreatedAt:            item.CreatedAt,
			UpdatedAt:            item.UpdatedAt,
		})
	}

	return items
}

func toOutletsKeysetPage(output merchantuc.ListOutletsOutput) corepagination.KeysetPage[outletResponse] {
	meta := corepagination.KeysetMeta{PaginationType: "keyset"}
	if output.Keyset != nil {
		meta = *output.Keyset
	}

	return corepagination.KeysetPage[outletResponse]{
		Data: toOutletResponses(output),
		Meta: meta,
	}
}

func toOutletsOffsetPage(output merchantuc.ListOutletsOutput) corepagination.OffsetPage[outletResponse] {
	meta := corepagination.PageMeta{PaginationType: "page"}
	if output.Page != nil {
		meta = *output.Page
	}

	return corepagination.OffsetPage[outletResponse]{
		Data: toOutletResponses(output),
		Meta: meta,
	}
}

func toListSalesInput(c *gin.Context) (merchantuc.ListSalesInput, bool) {
	const op = "merchantrs.toListSalesInput"

	workspace, ok := permission.MerchantWorkspaceFromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: merchant workspace is missing", op)))

		return merchantuc.ListSalesInput{}, false
	}

	mode, ok := parsePaginationMode(c)
	if !ok {
		return merchantuc.ListSalesInput{}, false
	}

	channelRaw := strings.TrimSpace(c.Query("purchase_channel"))
	var purchaseChannel model.PurchaseChannel
	if channelRaw != "" {
		purchaseChannel = model.PurchaseChannel(channelRaw)
		if !purchaseChannel.IsValid() {
			serdser.SerValidationErr(c, "purchase_channel", "validation.purchase_channel_invalid")
			return merchantuc.ListSalesInput{}, false
		}
	}

	var receiptID *model.ContractID
	if raw := strings.TrimSpace(c.Query("receipt_id")); raw != "" {
		id, err := model.ParseContractID(raw)
		if err != nil || id.IsZero() {
			serdser.SerValidationErr(c, "receipt_id", "validation.contract_id_invalid")
			return merchantuc.ListSalesInput{}, false
		}
		receiptID = &id
	}

	input := merchantuc.ListSalesInput{
		ReceiptID:          receiptID,
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		PurchaseChannel:    purchaseChannel,
		Mode:               mode,
	}

	switch mode {
	case merchantuc.PaginationModePage:
		page, pageOK := pagination.ParseOffset(c)
		if !pageOK {
			return merchantuc.ListSalesInput{}, false
		}

		page.Order = corepagination.OrderDesc
		page.Sort = corepagination.DefaultSort
		input.Offset = page

	default:
		page, pageOK := pagination.ParseKeyset(c)
		if !pageOK {
			return merchantuc.ListSalesInput{}, false
		}

		page.Order = corepagination.OrderDesc
		input.Keyset = page
	}

	return input, true
}

type salePayoutObservationResponse struct {
	Sequence             int                                       `json:"sequence"`
	AmountMinor          uint64                                    `json:"amount_minor"`
	ScheduleStatus       model.MerchantSettlementInstallmentStatus `json:"schedule_status"`
	ObservedPayoutStatus *string                                   `json:"observed_payout_status"`
	ObservedAt           *time.Time                                `json:"observed_at"`
	EvidenceConflict     bool                                      `json:"evidence_conflict"`
}

type pointSaleResponse struct {
	PayoutObservations     []salePayoutObservationResponse  `json:"payout_observations"`
	ReceiptID              model.ContractID                 `json:"receipt_id" swaggertype:"string" format:"uuid"`
	PointID                *model.MerchantAcceptancePointID `json:"acceptance_point_id" swaggertype:"string" format:"uuid"`
	PlanID                 *model.FinancingPlanID           `json:"financing_plan_id" swaggertype:"string" format:"uuid"`
	PlanVersionID          *model.FinancingPlanVersionID    `json:"financing_plan_version_id" swaggertype:"string" format:"uuid"`
	PlanCode               *string                          `json:"financing_plan_code"`
	CreditKind             *model.CreditKind                `json:"credit_kind"`
	MerchantDisplayName    *string                          `json:"merchant_display_name"`
	Description            *string                          `json:"description,omitempty" i18n:"verbatim"`
	UpfrontReceivedMinor   *uint64                          `json:"upfront_received_amount_minor"`
	FinancedAmountMinor    *uint64                          `json:"financed_amount_minor"`
	SettlementPayableMinor *uint64                          `json:"settlement_payable_amount_minor"`
	// Plan status is not payout status; see settlement details for actual payout evidence.
	SettlementPlanStatus *model.MerchantSettlementPlanStatus `json:"settlement_plan_status"`
}

func toPointSaleResponse(item merchantuc.Sale) *pointSaleResponse {
	if item.PointID == nil {
		return nil
	}
	observations := make([]salePayoutObservationResponse, 0, len(item.PointPayoutObservations))
	for _, row := range item.PointPayoutObservations {
		observations = append(observations, salePayoutObservationResponse(row))
	}
	return &pointSaleResponse{
		PayoutObservations: observations,
		ReceiptID:          item.ID, PointID: item.PointID, PlanID: item.PointPlanID,
		PlanVersionID: item.PointPlanVersionID, PlanCode: item.PointPlanCode, CreditKind: item.PointCreditKind,
		MerchantDisplayName: item.PointMerchantDisplayName, Description: item.PointDescription,
		UpfrontReceivedMinor: item.PointUpfrontReceivedMinor, FinancedAmountMinor: item.PointFinancedAmountMinor,
		SettlementPayableMinor: item.PointSettlementPayableMinor, SettlementPlanStatus: item.PointSettlementPlanStatus,
	}
}

type saleResponse struct {
	PointPurchase                 *pointSaleResponse             `json:"point_purchase,omitempty"`
	ID                            uuid.UUID                      `json:"id" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6" format:"uuid"`
	CustomerID                    model.CustomerID               `json:"customer_id" example:"7c9e6679-7425-40de-944b-e07fc1f90ae7" format:"uuid"`
	MerchantOutletID              *model.MerchantOutletID        `json:"merchant_outlet_id,omitempty" format:"uuid"`
	PurchaseChannel               model.PurchaseChannel          `json:"purchase_channel" example:"payment_link" enums:"online,pos,payment_link"`
	RequestedAmountMinor          uint64                         `json:"requested_amount_minor" example:"150000000"`
	RemainingPrincipalAmountMinor uint64                         `json:"remaining_principal_amount_minor" example:"100000000"`
	Currency                      model.Currency                 `json:"currency" example:"IRR"`
	InstallmentCount              int                            `json:"installment_count" example:"4"`
	Status                        model.ContractStatus           `json:"status" example:"active" enums:"active,canceling,completed,canceled,defaulted"`
	ActivatedAt                   *time.Time                     `json:"activated_at,omitempty" example:"2026-08-09T12:10:00Z"`
	CheckoutCompletedAt           time.Time                      `json:"checkout_completed_at" example:"2026-08-09T12:15:00Z"`
	CompletionMethod              model.CheckoutCompletionMethod `json:"completion_method" example:"automatic" enums:"automatic,merchant_verified"`
	CreatedAt                     time.Time                      `json:"created_at" example:"2026-08-09T12:00:00Z"`
}

func toSaleResponses(output merchantuc.ListSalesOutput) []saleResponse {
	items := make([]saleResponse, 0, len(output.Sales))
	for _, item := range output.Sales {
		items = append(items, saleResponse{
			PointPurchase:                 toPointSaleResponse(item),
			ID:                            item.ID.UUID(),
			CustomerID:                    item.CustomerID,
			MerchantOutletID:              item.MerchantOutletID,
			PurchaseChannel:               item.PurchaseChannel,
			RequestedAmountMinor:          item.RequestedAmountMinor,
			RemainingPrincipalAmountMinor: item.RemainingPrincipalAmountMinor,
			Currency:                      item.Currency,
			InstallmentCount:              item.InstallmentCount,
			Status:                        item.Status,
			ActivatedAt:                   item.ActivatedAt,
			CreatedAt:                     item.CreatedAt,
			CheckoutCompletedAt:           item.CheckoutCompletedAt,
			CompletionMethod:              item.CompletionMethod,
		})
	}

	return items
}

func toSalesKeysetPage(output merchantuc.ListSalesOutput) corepagination.KeysetPage[saleResponse] {
	meta := corepagination.KeysetMeta{PaginationType: "keyset"}
	if output.Keyset != nil {
		meta = *output.Keyset
	}

	return corepagination.KeysetPage[saleResponse]{
		Data: toSaleResponses(output),
		Meta: meta,
	}
}

func toSalesOffsetPage(output merchantuc.ListSalesOutput) corepagination.OffsetPage[saleResponse] {
	meta := corepagination.PageMeta{PaginationType: "page"}
	if output.Page != nil {
		meta = *output.Page
	}

	return corepagination.OffsetPage[saleResponse]{
		Data: toSaleResponses(output),
		Meta: meta,
	}
}
