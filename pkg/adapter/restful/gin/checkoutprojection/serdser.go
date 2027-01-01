package checkoutprojection

import (
	"context"
	"time"

	resti18n "github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
)

// HostedCreditOptionSchema is the shared Hosted and Payment Link credit choice projection.
type HostedCreditOptionSchema struct {
	PlanID                        *model.FinancingPlanID         `json:"financing_plan_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanVersionID                 *model.FinancingPlanVersionID  `json:"financing_plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanCode                      string                         `json:"financing_plan_code,omitempty"`
	DisplayName                   string                         `json:"display_name,omitempty"`
	InitialPaymentRequired        *bool                          `json:"initial_payment_required,omitempty"`
	PreviewFinancedAmountMinor    *uint64                        `json:"preview_financed_amount_minor,omitempty"`
	PreviewDownPaymentAmountMinor *uint64                        `json:"preview_down_payment_amount_minor,omitempty"`
	CreditKind                    model.CreditKind               `json:"credit_kind" enums:"pay_in_installments,pay_next_month"`
	Available                     bool                           `json:"available" example:"true"`
	Reason                        *CreditKindPreviewReasonSchema `json:"reason,omitempty"`
	RemainingAmountMinor          uint64                         `json:"remaining_amount_minor,omitempty" example:"500000000"`
	SpendableAmountMinor          uint64                         `json:"spendable_amount_minor,omitempty" example:"500000000"`
	PurchaseAllowed               bool                           `json:"purchase_allowed" example:"true"`
	FinancingPlan                 *FinancingPlanSchema           `json:"financing_plan,omitempty"`
	InstallmentCount              int                            `json:"installment_count,omitempty" example:"4"`
} // @name checkoutsessionrs.HostedCreditOptionSchema

// CreditKindPreviewReasonSchema carries only stable, localizable public reasons.
type CreditKindPreviewReasonSchema struct {
	Code    string `json:"code" example:"CREDIT_KIND_DISABLED"`
	Message string `json:"message" example:"This merchant does not offer the selected credit kind." i18n:"localized"`
} // @name checkoutsessionrs.CreditKindPreviewReasonSchema

// HostedOfferSchema projects financing terms, not account-level available credit.
// Payment Link may additionally disclose the frozen fee breakdown and safe
// denial reason to the authenticated owner; the public hosted shape is unchanged.
type HostedOfferSchema struct {
	PlanID                          *model.FinancingPlanID         `json:"financing_plan_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanVersionID                   *model.FinancingPlanVersionID  `json:"financing_plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	Reason                          *CreditKindPreviewReasonSchema `json:"reason,omitempty"`
	CustomerFinancingFeeAmountMinor *uint64                        `json:"customer_financing_fee_amount_minor,omitempty"`
	Outcome                         checkoutsessionuc.OfferOutcome `json:"outcome" enums:"approved,denied"`
	CreditKind                      model.CreditKind               `json:"credit_kind,omitempty" enums:"pay_in_installments,pay_next_month"`
	FinancingPlan                   *FinancingPlanSchema           `json:"financing_plan,omitempty"`
	RequestedAmountMinor            *uint64                        `json:"requested_amount_minor,omitempty"`
	ApprovedFinancedAmountMinor     *uint64                        `json:"approved_financed_amount_minor,omitempty"`
	RequiredDownPaymentAmountMinor  *uint64                        `json:"required_down_payment_amount_minor,omitempty"`
	Currency                        model.Currency                 `json:"currency,omitempty"`
	OfferExpiresAt                  *time.Time                     `json:"offer_expires_at,omitempty"`
	InstallmentCount                *int                           `json:"installment_count,omitempty"`
	PayableNowAmountMinor           *uint64                        `json:"payable_now_amount_minor,omitempty"`
	TotalPayableAmountMinor         *uint64                        `json:"total_payable_amount_minor,omitempty"`
	Installments                    []OfferInstallmentSchema       `json:"installments,omitempty"`
	CheckoutAction                  *CheckoutActionSchema          `json:"checkout_action,omitempty"`
} // @name checkoutsessionrs.HostedOfferSchema

// CheckoutActionSchema is the swagger-stable checkout action projection.
type CheckoutActionSchema struct {
	Type               decisionuc.CheckoutActionType `json:"type" enums:"confirm_and_pay,confirm_purchase"`
	PaymentRequired    bool                          `json:"payment_required"`
	PaymentAmountMinor uint64                        `json:"payment_amount_minor"`
} // @name checkoutsessionrs.CheckoutActionSchema

// OfferInstallmentSchema is the swagger-stable installment projection.
type OfferInstallmentSchema struct {
	InstallmentOrder int       `json:"installment_order"`
	DueAt            time.Time `json:"due_at"`
	TotalAmountMinor uint64    `json:"total_amount_minor"`
	// Only authenticated Payment Link offers include the frozen component split.
	PrincipalAmountMinor *uint64 `json:"principal_amount_minor,omitempty"`
	BaseFeeAmountMinor   *uint64 `json:"base_fee_amount_minor,omitempty"`
} // @name checkoutsessionrs.OfferInstallmentSchema

// FinancingPlanSchema is the public Financing Plan summary on checkout offers.
type FinancingPlanSchema struct {
	Code                   string `json:"code" example:"pay_in_4_upfront"`
	Name                   string `json:"name,omitempty" example:"Pay in 4 (upfront)"`
	Version                int    `json:"version" example:"1"`
	InstallmentCount       int    `json:"installment_count" example:"4"`
	InitialPaymentRequired bool   `json:"initial_payment_required" example:"true"`
} // @name checkoutsessionrs.FinancingPlanSchema

// OfferSchema is the swagger-stable financing offer projection.
//
// A denied offer normally carries only outcome. When denial is a capacity
// shortfall (insufficient available credit), available_credit_minor may also be
// present so Partner on_create SelectCreditKind can explain the refusal.
type OfferSchema struct {
	Outcome                        checkoutsessionuc.OfferOutcome `json:"outcome" enums:"approved,denied"`
	CreditKind                     model.CreditKind               `json:"credit_kind,omitempty" enums:"pay_in_installments,pay_next_month"`
	FinancingPlan                  *FinancingPlanSchema           `json:"financing_plan,omitempty"`
	AvailableCreditMinor           *uint64                        `json:"available_credit_amount_minor,omitempty"`
	RequestedAmountMinor           *uint64                        `json:"requested_amount_minor,omitempty"`
	ApprovedFinancedAmountMinor    *uint64                        `json:"approved_financed_amount_minor,omitempty"`
	RequiredDownPaymentAmountMinor *uint64                        `json:"required_down_payment_amount_minor,omitempty"`
	Currency                       model.Currency                 `json:"currency,omitempty"`
	OfferExpiresAt                 *time.Time                     `json:"offer_expires_at,omitempty"`
	InstallmentCount               *int                           `json:"installment_count,omitempty"`
	PayableNowAmountMinor          *uint64                        `json:"payable_now_amount_minor,omitempty"`
	TotalPayableAmountMinor        *uint64                        `json:"total_payable_amount_minor,omitempty"`
	Installments                   []OfferInstallmentSchema       `json:"installments,omitempty"`
	CheckoutAction                 *CheckoutActionSchema          `json:"checkout_action,omitempty"`
} // @name checkoutsessionrs.OfferSchema

// CancelResponseSchema is the shared checkout cancellation response.
type CancelResponseSchema struct {
	CheckoutSessionToken string                      `json:"checkout_session_token" example:"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	Status               model.CheckoutSessionStatus `json:"status" enums:"canceled"`
	ReturnURL            string                      `json:"return_url"`
} // @name checkoutsessionrs.CancelResponseSchema

func HostedCreditOption(option checkoutsessionuc.CreditOption) HostedCreditOptionSchema {
	out := HostedCreditOptionSchema{
		CreditKind:           option.CreditKind,
		Available:            option.Available,
		Reason:               creditKindReason(option.Reason),
		RemainingAmountMinor: option.RemainingAmountMinor,
		SpendableAmountMinor: option.SpendableAmountMinor,
		PurchaseAllowed:      option.PurchaseAllowed,
		FinancingPlan:        FinancingPlan(option.FinancingPlan),
		InstallmentCount:     option.InstallmentCount,
	}
	if option.PointPlan.IsValid() {
		out.PlanID = &option.PointPlan.PlanID
		out.PlanVersionID = &option.PointPlan.PlanVersionID
		out.PlanCode = option.FinancingPlan.Code
		out.DisplayName = option.PlanDisplayName
		out.InitialPaymentRequired = &option.FinancingPlan.InitialPaymentRequired
		out.PreviewFinancedAmountMinor = option.PreviewFinancedAmountMinor
		out.PreviewDownPaymentAmountMinor = option.PreviewDownPaymentAmountMinor
	}
	return out
}

func creditKindReason(reason *checkoutsessionuc.CreditKindPreviewReason) *CreditKindPreviewReasonSchema {
	if reason == nil {
		return nil
	}

	return &CreditKindPreviewReasonSchema{Code: reason.Code, Message: reason.MessageKey}
}

// ProjectPaymentLinkCreditOption reuses the hosted plan projection with the
// authenticated endpoint's localized business reason.
func ProjectPaymentLinkCreditOption(ctx context.Context, option checkoutsessionuc.CreditOption) HostedCreditOptionSchema {
	result := HostedCreditOption(option)
	localizeCreditKindReason(ctx, result.Reason)

	return result
}

func localizeCreditKindReason(ctx context.Context, reason *CreditKindPreviewReasonSchema) {
	if reason == nil {
		return
	}

	if message, err := resti18n.Localize(ctx, reason.Message, nil); err == nil && message != "" {
		reason.Message = message
	}
}

// ProjectPaymentLinkOffer extends the credit-safe Hosted presentation for the
// authenticated owner. The fee amounts are projected from Core, not recalculated.
func ProjectPaymentLinkOffer(
	ctx context.Context,
	offer checkoutsessionuc.Offer,
	session model.CheckoutSession,
) *HostedOfferSchema {
	if offer.Outcome != checkoutsessionuc.ApprovedOfferOutcome && offer.Outcome != checkoutsessionuc.DeniedOfferOutcome {
		return nil
	}

	result := HostedOffer(offer)
	if offer.Outcome == checkoutsessionuc.DeniedOfferOutcome {
		result.CreditKind = session.SelectedCreditKind
		result.RequestedAmountMinor = &session.RequestedAmountMinor
		result.Currency = session.Currency
		result.Reason = creditKindReason(offer.Reason)
		localizeCreditKindReason(ctx, result.Reason)

		return &result
	}

	result.CustomerFinancingFeeAmountMinor = &offer.CustomerFinancingFeeAmountMinor
	for i, row := range offer.Installments {
		result.Installments[i].PrincipalAmountMinor = &row.PrincipalAmountMinor
		result.Installments[i].BaseFeeAmountMinor = &row.BaseFeeAmountMinor
	}

	return &result
}

func HostedOffer(offer checkoutsessionuc.Offer) HostedOfferSchema {
	full := Offer(offer)

	out := HostedOfferSchema{
		Outcome:                        full.Outcome,
		CreditKind:                     full.CreditKind,
		FinancingPlan:                  full.FinancingPlan,
		RequestedAmountMinor:           full.RequestedAmountMinor,
		ApprovedFinancedAmountMinor:    full.ApprovedFinancedAmountMinor,
		RequiredDownPaymentAmountMinor: full.RequiredDownPaymentAmountMinor,
		Currency:                       full.Currency,
		OfferExpiresAt:                 full.OfferExpiresAt,
		InstallmentCount:               full.InstallmentCount,
		PayableNowAmountMinor:          full.PayableNowAmountMinor,
		TotalPayableAmountMinor:        full.TotalPayableAmountMinor,
		Installments:                   full.Installments,
		CheckoutAction:                 full.CheckoutAction,
	}
	if offer.PointPlan.IsValid() {
		out.PlanID = &offer.PointPlan.PlanID
		out.PlanVersionID = &offer.PointPlan.PlanVersionID
	}
	return out
}

func Offer(offer checkoutsessionuc.Offer) OfferSchema {
	// A denied offer normally exposes only the outcome. Capacity shortfalls may
	// additionally include available_credit_minor so Partner UIs can explain
	// insufficient credit without leaking policy-denial balances.
	if offer.Outcome != checkoutsessionuc.ApprovedOfferOutcome {
		resp := OfferSchema{Outcome: offer.Outcome}
		if offer.ExposeAvailableCredit {
			credit := offer.AvailableCreditMinor
			resp.AvailableCreditMinor = &credit
		}

		return resp
	}

	installments := make([]OfferInstallmentSchema, 0, len(offer.Installments))
	for _, row := range offer.Installments {
		installments = append(installments, OfferInstallmentSchema{
			InstallmentOrder: row.InstallmentOrder,
			DueAt:            row.DueAt,
			TotalAmountMinor: row.TotalAmountMinor,
		})
	}

	resp := OfferSchema{
		Outcome:                        offer.Outcome,
		CreditKind:                     offer.CreditKind,
		AvailableCreditMinor:           &offer.AvailableCreditMinor,
		RequestedAmountMinor:           &offer.RequestedAmountMinor,
		ApprovedFinancedAmountMinor:    &offer.ApprovedFinancedAmountMinor,
		RequiredDownPaymentAmountMinor: &offer.RequiredDownPaymentAmountMinor,
		Currency:                       offer.Currency,
		OfferExpiresAt:                 offer.OfferExpiresAt,
		InstallmentCount:               &offer.InstallmentCount,
		PayableNowAmountMinor:          &offer.PayableNowAmountMinor,
		TotalPayableAmountMinor:        &offer.TotalPayableAmountMinor,
		Installments:                   installments,
	}

	if plan := FinancingPlan(offer.FinancingPlan); plan != nil {
		resp.FinancingPlan = plan
	}

	if offer.CheckoutAction != nil {
		action := CheckoutActionSchema{
			Type:               offer.CheckoutAction.Type,
			PaymentRequired:    offer.CheckoutAction.PaymentRequired,
			PaymentAmountMinor: offer.CheckoutAction.PaymentAmountMinor,
		}
		resp.CheckoutAction = &action
	}

	return resp
}

func FinancingPlan(plan model.FinancingPlanPresentation) *FinancingPlanSchema {
	if plan.Code == "" || plan.Version < 1 {
		return nil
	}

	return &FinancingPlanSchema{
		Code:                   plan.Code,
		Version:                plan.Version,
		InstallmentCount:       plan.InstallmentCount,
		InitialPaymentRequired: plan.InitialPaymentRequired,
	}
}

func CancelResponse(output checkoutsessionuc.CancelOutput) CancelResponseSchema {
	return CancelResponseSchema{
		CheckoutSessionToken: output.Session.PublicToken.String(),
		Status:               output.Session.Status,
		ReturnURL:            output.ReturnURL,
	}
}
