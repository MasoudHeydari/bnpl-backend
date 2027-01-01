package creditallocationrs

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/creditallocationuc"
)

func actor(c *gin.Context) (string, bool) {
	auth, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("authentication context missing")))
		return "", false
	}
	return auth.SubjectID.String(), true
}

func write(c *gin.Context, data any, err error) {
	if err != nil {
		serdser.SerErr(c, err)
		return
	}
	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeCreditAllocationConfigured, serdser.SuccessMessageCreditAllocationConfigured, data)
}

func read(c *gin.Context, data any, err error) {
	if err != nil {
		serdser.SerErr(c, err)
		return
	}
	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeCreditAllocationRetrieved, serdser.SuccessMessageCreditAllocationRetrieved, data)
}

func limit(c *gin.Context) (int, bool) {
	n, err := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if err != nil || n < 1 || n > 500 {
		bad(c, "limit")
		return 0, false
	}
	return n, true
}

func idParam(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil || id == uuid.Nil {
		bad(c, name)
		return uuid.Nil, false
	}
	return id, true
}

type groupRequest struct {
	Name    string `json:"name" binding:"required"`
	Enabled *bool  `json:"enabled" binding:"required"`
}

// parseEligibilityJSON accepts exactly one JSON array and limits decoded rows.
// A malformed body never becomes a partially applied import.
func parseEligibilityJSON(body io.Reader, maxItems int) ([]creditallocationuc.EligibilityInput, error) {
	d := serdser.NewStrictJSONDecoder(body)
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	if token != json.Delim('[') {
		return nil, fmt.Errorf("expected eligibility array")
	}
	rows := make([]creditallocationuc.EligibilityInput, 0)
	for d.More() {
		if len(rows) >= maxItems {
			return nil, fmt.Errorf("eligibility item limit exceeded")
		}
		var row eligibilityRequest
		if err := d.Decode(&row); err != nil {
			return nil, err
		}
		rows = append(rows, toEligibilityInput(row))
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("empty eligibility array")
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("unexpected trailing JSON")
	}
	return rows, nil
}

// requireJSON refuses alternate content types before parsing a request body.
func requireJSON(c *gin.Context) bool {
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/json" {
		serdser.SerErr(c, errUnsupportedJSONMedia())
		return false
	}
	return true
}

// bindRuleJSON uses a strict single object so defaults cannot accept an amount
// or other configuration fields that have no meaning for public assessment.
func bindRuleJSON(c *gin.Context, req any) bool {
	if !requireJSON(c) {
		return false
	}
	trailing, err := serdser.DecodeStrictJSON(c.Request.Body, req)
	if trailing || err != nil {
		jsonBodyError(c, err)
		return false
	}
	return true
}

type eligibilityRequest struct {
	NationalCode string  `json:"national_code"`
	GroupCode    *string `json:"group_code"`
} // @name creditallocationrs.EligibilityRequestSchema

func toEligibilityInput(in eligibilityRequest) creditallocationuc.EligibilityInput {
	return creditallocationuc.EligibilityInput{
		NationalCode: in.NationalCode,
		GroupCode:    in.GroupCode,
	}
}

type ruleRequest struct {
	Scope            model.CreditAllocationScope    `json:"scope" binding:"required" enums:"group,individual"`
	GroupCode        *string                        `json:"group_code"`
	EligibilityID    *uuid.UUID                     `json:"eligibility_id"`
	CreditKind       model.CreditKind               `json:"credit_kind" binding:"required" enums:"pay_in_installments,pay_next_month"`
	Currency         model.Currency                 `json:"currency" binding:"required" enums:"IRR"`
	Strategy         model.CreditAllocationStrategy `json:"strategy" binding:"required" enums:"disabled,fixed_limit,deny,inherit"`
	FixedAmountMinor uint64                         `json:"fixed_amount_minor"`
} // @name creditallocationrs.RuleRequestSchema

func toRuleInput(in ruleRequest) creditallocationuc.RuleInput {
	return creditallocationuc.RuleInput{
		Scope:            in.Scope,
		GroupCode:        in.GroupCode,
		EligibilityID:    in.EligibilityID,
		CreditKind:       in.CreditKind,
		Currency:         in.Currency,
		Strategy:         in.Strategy,
		FixedAmountMinor: in.FixedAmountMinor,
	}
}

type defaultRequest struct {
	CreditKind model.CreditKind `json:"credit_kind" binding:"required" enums:"pay_in_installments,pay_next_month"`
	Currency   model.Currency   `json:"currency" binding:"required" enums:"IRR"`
	Enabled    *bool            `json:"enabled" binding:"required"`
} // @name creditallocationrs.DefaultRequestSchema

func toDefaultInput(in defaultRequest) creditallocationuc.DefaultInput {
	return creditallocationuc.DefaultInput{
		CreditKind: in.CreditKind,
		Currency:   in.Currency,
		Enabled:    in.Enabled,
	}
}

type creditGroupResponse struct {
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	Enabled   bool      `json:"enabled"`
	UpdatedBy string    `json:"updated_by"`
	UpdatedAt time.Time `json:"updated_at"`
} // @name creditallocationrs.CreditGroupResponseSchema

func toCreditGroupResponse(in model.CreditGroup) creditGroupResponse {
	return creditGroupResponse{
		Code:      in.Code,
		Name:      in.Name,
		Enabled:   in.Enabled,
		UpdatedBy: in.UpdatedBy,
		UpdatedAt: in.UpdatedAt,
	}
}

type creditEligibilityEntryResponse struct {
	ID            uuid.UUID            `json:"id"`
	NationalCode  string               `json:"national_code"`
	CreditOwnerID *model.CreditOwnerID `json:"credit_owner_id,omitempty"`
	CreatedBy     string               `json:"created_by"`
	CreatedAt     time.Time            `json:"created_at"`
} // @name creditallocationrs.CreditEligibilityEntryResponseSchema

func toCreditEligibilityEntryResponse(in model.CreditEligibilityEntry) creditEligibilityEntryResponse {
	return creditEligibilityEntryResponse{
		ID:            in.ID,
		NationalCode:  in.NationalCode,
		CreditOwnerID: in.CreditOwnerID,
		CreatedBy:     in.CreatedBy,
		CreatedAt:     in.CreatedAt,
	}
}

type creditGroupMembershipResponse struct {
	EligibilityID uuid.UUID `json:"eligibility_id"`
	Version       int64     `json:"version"`
	GroupCode     *string   `json:"group_code"`
	CreatedBy     string    `json:"created_by"`
	CreatedAt     time.Time `json:"created_at"`
} // @name creditallocationrs.CreditGroupMembershipResponseSchema

func toCreditGroupMembershipResponse(in model.CreditGroupMembership) creditGroupMembershipResponse {
	return creditGroupMembershipResponse{
		EligibilityID: in.EligibilityID,
		Version:       in.Version,
		GroupCode:     in.GroupCode,
		CreatedBy:     in.CreatedBy,
		CreatedAt:     in.CreatedAt,
	}
}

type creditAllocationRuleResponse struct {
	ID               model.CreditAllocationRuleID   `json:"id"`
	Scope            model.CreditAllocationScope    `json:"scope"`
	GroupCode        *string                        `json:"group_code,omitempty"`
	EligibilityID    *uuid.UUID                     `json:"eligibility_id,omitempty"`
	CreditKind       model.CreditKind               `json:"credit_kind"`
	Currency         model.Currency                 `json:"currency"`
	Strategy         model.CreditAllocationStrategy `json:"strategy"`
	FixedAmountMinor uint64                         `json:"fixed_amount_minor"`
	Version          int64                          `json:"version"`
	CreatedBy        string                         `json:"created_by"`
	CreatedAt        time.Time                      `json:"created_at"`
} // @name creditallocationrs.CreditAllocationRuleResponseSchema

func toCreditAllocationRuleResponse(in model.CreditAllocationRule) creditAllocationRuleResponse {
	return creditAllocationRuleResponse{
		ID:               in.ID,
		Scope:            in.Scope,
		GroupCode:        in.GroupCode,
		EligibilityID:    in.EligibilityID,
		CreditKind:       in.CreditKind,
		Currency:         in.Currency,
		Strategy:         in.Strategy,
		FixedAmountMinor: in.FixedAmountMinor,
		Version:          in.Version,
		CreatedBy:        in.CreatedBy,
		CreatedAt:        in.CreatedAt,
	}
}

type creditRequestSummaryResponse struct {
	ID          model.CreditRequestID     `json:"id" swaggertype:"string" format:"uuid"`
	Status      model.CreditRequestStatus `json:"status" enums:"pending,processing,approved,rejected,canceled"`
	ReasonCode  string                    `json:"reason_code,omitempty"`
	RequestedAt time.Time                 `json:"requested_at"`
} // @name creditallocationrs.CreditRequestSummaryResponseSchema

func toCreditRequestSummaryResponse(in model.CreditRequestSummary) creditRequestSummaryResponse {
	return creditRequestSummaryResponse{
		ID:          in.ID,
		Status:      in.Status,
		ReasonCode:  in.ReasonCode,
		RequestedAt: in.RequestedAt,
	}
}

type eligibilityOutputResponse struct {
	Entry      creditEligibilityEntryResponse `json:"entry"`
	Membership *creditGroupMembershipResponse `json:"membership"`
} // @name creditallocationrs.EligibilityOutputResponseSchema

func toEligibilityOutputResponse(in creditallocationuc.EligibilityOutput) eligibilityOutputResponse {
	return eligibilityOutputResponse{
		Entry:      toCreditEligibilityEntryResponse(in.Entry),
		Membership: serdser.MapOptional(in.Membership, toCreditGroupMembershipResponse),
	}
}

type pendingRequestResponse struct {
	Request       creditRequestSummaryResponse `json:"request"`
	CustomerID    model.CustomerID             `json:"customer_id"`
	CreditOwnerID model.CreditOwnerID          `json:"credit_owner_id"`
	CreditKind    model.CreditKind             `json:"credit_kind"`
} // @name creditallocationrs.PendingRequestResponseSchema

func toPendingRequestResponse(in creditallocationuc.PendingRequest) pendingRequestResponse {
	return pendingRequestResponse{
		Request:       toCreditRequestSummaryResponse(in.Request),
		CustomerID:    in.CustomerID,
		CreditOwnerID: in.CreditOwnerID,
		CreditKind:    in.CreditKind,
	}
}

func parseDefaultInput(c *gin.Context) (creditallocationuc.DefaultInput, bool) {
	var req defaultRequest
	if !bindRuleJSON(c, &req) {
		return creditallocationuc.DefaultInput{}, false
	}
	return toDefaultInput(req), true
}

func parseRuleInput(c *gin.Context) (creditallocationuc.RuleInput, bool) {
	var req ruleRequest
	if !bindRuleJSON(c, &req) {
		return creditallocationuc.RuleInput{}, false
	}
	return toRuleInput(req), true
}

func parseEligibilityInput(c *gin.Context) (creditallocationuc.EligibilityInput, bool) {
	var req eligibilityRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return creditallocationuc.EligibilityInput{}, false
	}
	return toEligibilityInput(req), true
}

func groupParams(c *gin.Context) (string, string, bool, bool) {
	var req groupRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return "", "", false, false
	}

	return c.Param("group_code"), req.Name, *req.Enabled, true
}

func eligibilityListParams(c *gin.Context) (*string, *uuid.UUID, int, bool) {
	n, ok := limit(c)
	if !ok {
		return nil, nil, 0, false
	}
	var group *string
	if v := c.Query("group_code"); v != "" {
		group = &v
	}
	var after *uuid.UUID
	if v := c.Query("after_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			bad(c, "after_id")
			return nil, nil, 0, false
		}
		after = &id
	}
	return group, after, n, true
}

func pendingRequestListParams(c *gin.Context) (model.CreditKind, time.Time, int, bool) {
	n, ok := limit(c)
	if !ok {
		return "", time.Time{}, 0, false
	}
	var before time.Time
	if v := c.Query("before_requested_at"); v != "" {
		var err error
		before, err = time.Parse(time.RFC3339Nano, v)
		if err != nil {
			bad(c, "before_requested_at")
			return "", time.Time{}, 0, false
		}
	}
	return model.CreditKind(c.Query("credit_kind")), before, n, true
}

func importEligibilityParams(c *gin.Context, maxBytes int64, maxItems int) ([]creditallocationuc.EligibilityInput, bool) {
	if !requireJSON(c) {
		return nil, false
	}
	if c.Request.ContentLength > maxBytes {
		jsonBodyError(c, &http.MaxBytesError{Limit: maxBytes})
		return nil, false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
	rows, err := parseEligibilityJSON(c.Request.Body, maxItems)
	if err != nil {
		jsonBodyError(c, err)
		return nil, false
	}

	return rows, true
}

func toCreditEligibilityEntryResponses(in []model.CreditEligibilityEntry) []creditEligibilityEntryResponse {
	return serdser.MapSlice(in, toCreditEligibilityEntryResponse)
}

func toCreditAllocationRuleResponses(in []model.CreditAllocationRule) []creditAllocationRuleResponse {
	return serdser.MapSlice(in, toCreditAllocationRuleResponse)
}

func toCreditGroupResponses(in []model.CreditGroup) []creditGroupResponse {
	return serdser.MapSlice(in, toCreditGroupResponse)
}

func toPendingRequestResponses(in []creditallocationuc.PendingRequest) []pendingRequestResponse {
	return serdser.MapSlice(in, toPendingRequestResponse)
}
