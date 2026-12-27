package customercreditrs

import (
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/customercredituc"
)

func toAssignInitialLimitInput(c *gin.Context) (customercredituc.AssignInitialLimitInput, bool) {
	const op = "customercreditrs.toAssignInitialLimitInput"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authentication context is missing", op),
		))
		return customercredituc.AssignInitialLimitInput{}, false
	}

	kind := model.CreditKind(c.Query("credit_kind"))
	if !model.EffectiveCreditKind(kind).IsValid() {
		serdser.SerValidationErr(c, "credit_kind", "validation.credit_kind_invalid")
		return customercredituc.AssignInitialLimitInput{}, false
	}

	return customercredituc.AssignInitialLimitInput{
		SubjectID:  authCtx.SubjectID,
		CreditKind: kind,
	}, true
}

type decisionResponse struct {
	Outcome     creditLimitDecisionOutcome `json:"outcome" example:"limit_set" enums:"limit_set,denied"`
	ReasonCodes []string                   `json:"reason_codes"`
}

// creditLimitDecisionOutcome is the assign-initial-limit wire outcome subset.
type creditLimitDecisionOutcome string

const (
	creditLimitOutcomeLimitSet creditLimitDecisionOutcome = "limit_set"
	creditLimitOutcomeDenied   creditLimitDecisionOutcome = "denied"
)

type creditLimitResponse struct {
	AmountMinor   uint64                    `json:"amount_minor" example:"90000000"`
	Currency      model.Currency            `json:"currency" example:"IRR"`
	Status        model.CreditAccountStatus `json:"status" example:"active"`
	EffectiveFrom time.Time                 `json:"effective_from" example:"2026-08-09T12:00:00Z"`
	ExpiresAt     *time.Time                `json:"expires_at,omitempty" example:"2027-08-09T12:00:00Z"`
}

type assignInitialLimitResponse struct {
	Result              customercredituc.AssignInitialLimitResult `json:"result" example:"created"`
	CreditLimitDecision *decisionResponse                         `json:"credit_limit_decision,omitempty"`
	CreditRequest       *model.CreditRequestSummary               `json:"credit_request,omitempty"`
	CreditLimit         *creditLimitResponse                      `json:"credit_limit,omitempty"`
}

func toAssignInitialLimitResponse(output customercredituc.AssignInitialLimitOutput) assignInitialLimitResponse {
	decision := output.Decision

	reasonCodes := decision.ReasonCodes
	if reasonCodes == nil {
		reasonCodes = []string{}
	}

	resp := assignInitialLimitResponse{
		Result: output.Result, CreditRequest: output.CreditRequest,
	}
	if decision.Outcome != "" {
		resp.CreditLimitDecision = &decisionResponse{Outcome: mapCreditLimitDecisionOutcome(decision.Outcome), ReasonCodes: reasonCodes}
	}

	if output.CreditLimit == nil {
		return resp
	}

	limit := output.CreditLimit
	resp.CreditLimit = &creditLimitResponse{
		AmountMinor:   limit.LimitAmountMinor,
		Currency:      limit.Currency,
		Status:        limit.Status,
		EffectiveFrom: limit.EffectiveFrom,
		ExpiresAt:     limit.ExpiresAt,
	}

	return resp
}

func mapCreditLimitDecisionOutcome(outcome model.DecisionOutcome) creditLimitDecisionOutcome {
	switch outcome {
	case model.LimitSetDecisionOutcome:
		return creditLimitOutcomeLimitSet

	case model.DeniedDecisionOutcome:
		return creditLimitOutcomeDenied

	default:
		// Defensive: keep raw wire value rather than inventing approval semantics.
		return creditLimitDecisionOutcome(outcome)
	}
}

// creditSummaryResponse is the customer-facing credit inquiry payload.
//
// Field presence depends on status:
//   - active: limit/outstanding/remaining/spendable amounts, currency, purchase_allowed,
//     and expires_at when set (remaining stays visible while purchase_allowed is false)
//   - not_assigned: status only (assessment has not occurred)
//   - expired: status and expires_at only (reassessment required)
//
// CreditScope is an internal BNPL concept and must never appear here.
type creditSummaryResponse struct {
	CreditRequest          *model.CreditRequestSummary  `json:"credit_request,omitempty"`
	CreditUsage            customercredituc.CreditUsage `json:"credit_usage"`
	LimitAmountMinor       *uint64                      `json:"limit_amount_minor,omitempty" example:"90000000"`
	OutstandingAmountMinor *uint64                      `json:"outstanding_amount_minor,omitempty" example:"50000000"`
	RemainingAmountMinor   *uint64                      `json:"remaining_amount_minor,omitempty" example:"40000000"`
	AvailableAmountMinor   *uint64                      `json:"available_amount_minor,omitempty" example:"4000000"`
	// SpendableAmountMinor is the amount spendable right now; zero while
	// purchase_allowed is false.
	SpendableAmountMinor *uint64        `json:"spendable_amount_minor,omitempty" example:"4000000"`
	PurchaseAllowed      bool           `json:"purchase_allowed" example:"true"`
	Currency             model.Currency `json:"currency,omitempty" example:"IRR"`
	// Kept absent on legacy responses; supplied for monthly credit inquiries.
	CreditKind model.CreditKind               `json:"credit_kind,omitempty" enums:"pay_in_installments,pay_next_month"`
	Status     customercredituc.SummaryStatus `json:"status" example:"active"`
	ExpiresAt  *time.Time                     `json:"expires_at,omitempty" example:"2027-08-09T12:00:00Z"`
}

func toCreditSummaryResponse(output customercredituc.Output) creditSummaryResponse {
	resp := creditSummaryResponse{
		Status:        output.Status,
		CreditRequest: output.CreditRequest,
		CreditUsage:   output.CreditUsage,

		PurchaseAllowed: output.PurchaseAllowed,
	}
	if output.CreditKind == model.PayNextMonthCreditKind {
		resp.CreditKind = output.CreditKind
	}

	if resp.CreditUsage.Status == "" {
		resp.CreditUsage.Status = "unavailable"
		if output.Status == customercredituc.SummaryStatusActive {
			resp.CreditUsage.Status = "allowed"
		}
	}

	switch output.Status {
	case customercredituc.SummaryStatusExpired:
		resp.ExpiresAt = output.ExpiresAt
		return resp

	case customercredituc.SummaryStatusNotAssigned:
		return resp

	default:
		limit := output.LimitAmountMinor
		outstanding := output.OutstandingAmountMinor
		remaining := output.RemainingAmountMinor
		available := output.AvailableAmountMinor
		spendable := output.SpendableAmountMinor
		resp.LimitAmountMinor = &limit
		resp.OutstandingAmountMinor = &outstanding
		resp.RemainingAmountMinor = &remaining
		resp.AvailableAmountMinor = &available
		resp.SpendableAmountMinor = &spendable
		resp.Currency = output.Currency
		resp.ExpiresAt = output.ExpiresAt
		return resp
	}
}

type creditProductResponse struct {
	creditSummaryResponse
}

type allCreditSummariesResponse struct {
	Status  customercredituc.AllCreditStatus `json:"status" enums:"not_assigned,partially_assigned,assigned"`
	Credits []creditProductResponse          `json:"credits"`
}

func toAllCreditSummariesResponse(output customercredituc.AllSummariesOutput) allCreditSummariesResponse {
	response := allCreditSummariesResponse{
		Status:  output.Status,
		Credits: make([]creditProductResponse, 0, len(output.Credits)),
	}

	for _, item := range output.Credits {
		summary := toCreditSummaryResponse(item)
		// A uniform product array must identify pay-in-four as well as monthly.
		summary.CreditKind = item.CreditKind
		response.Credits = append(response.Credits, creditProductResponse{creditSummaryResponse: summary})
	}
	return response
}

type creditAssignmentResponse struct {
	CreditKind model.CreditKind `json:"credit_kind"`
	assignInitialLimitResponse
}

type allCreditAssignmentsResponse struct {
	Status  customercredituc.AllCreditStatus `json:"status" enums:"not_assigned,partially_assigned,assigned"`
	Credits []creditAssignmentResponse       `json:"credits"`
}

func toAllCreditAssignmentsResponse(output customercredituc.AllAssignmentsOutput) allCreditAssignmentsResponse {
	response := allCreditAssignmentsResponse{
		Status:  output.Status,
		Credits: make([]creditAssignmentResponse, 0, len(output.Credits)),
	}
	for _, item := range output.Credits {
		response.Credits = append(response.Credits, creditAssignmentResponse{
			CreditKind:                 item.CreditKind,
			assignInitialLimitResponse: toAssignInitialLimitResponse(item.Assignment),
		})
	}
	return response
}

func toGetInput(c *gin.Context) (customercredituc.Input, bool) {
	const op = "customercreditrs.toGetInput"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authentication context is missing", op),
		))
		return customercredituc.Input{}, false
	}

	// A customer can query each product explicitly, never a combined limit.
	// Unknown products fail at the authenticated HTTP boundary.
	kind := model.CreditKind(c.Query("credit_kind"))
	if !model.EffectiveCreditKind(kind).IsValid() {
		serdser.SerValidationErr(c, "credit_kind", "validation.credit_kind_invalid")
		return customercredituc.Input{}, false
	}

	return customercredituc.Input{
		SubjectID:  authCtx.SubjectID,
		CreditKind: kind,
	}, true
}
